package service

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/robfig/cron/v3"

	"prism/internal/alerting"
	"prism/internal/auth"
	"prism/internal/config"
	"prism/internal/intel"
	"prism/internal/intel/jobs"
	"prism/internal/keys"
	"prism/internal/ldc"
	"prism/internal/netutil"
	"prism/internal/node"
	"prism/internal/proxy"
	"prism/internal/routing"
	"prism/internal/state"
	"prism/internal/topology"
	"prism/internal/tron"
	"prism/internal/usage"
)

// GeoIPService defines the GeoIP interface for testing.
type GeoIPService interface {
	Lookup(ip netip.Addr) string
	LastUpdated() time.Time
	NextScheduledUpdate() time.Time
	UpdateNow() error
	Start() error
	Stop()
}

// ServiceError wraps an error with a code for API response mapping.
type ServiceError struct {
	Code    string // INVALID_ARGUMENT, NOT_FOUND, CONFLICT, FORBIDDEN, INTERNAL
	Message string
	Err     error
}

func (e *ServiceError) Error() string { return e.Message }
func (e *ServiceError) Unwrap() error { return e.Err }

func invalidArg(msg string) *ServiceError {
	return &ServiceError{Code: "INVALID_ARGUMENT", Message: msg}
}

func notFound(msg string) *ServiceError {
	return &ServiceError{Code: "NOT_FOUND", Message: msg}
}

func conflict(msg string) *ServiceError {
	return &ServiceError{Code: "CONFLICT", Message: msg}
}

// forbidden reports a valid, authenticated caller that may not perform this
// action. It is distinct from NOT_FOUND so a console can tell "you are not
// allowed" from "it is not there", and from INVALID_ARGUMENT so it cannot be
// fixed by editing the request.
func forbidden(msg string) *ServiceError {
	return &ServiceError{Code: "FORBIDDEN", Message: msg}
}

func unavailable(msg string) *ServiceError {
	return &ServiceError{Code: "UNAVAILABLE", Message: msg}
}

func internal(msg string, err error) *ServiceError {
	return &ServiceError{Code: "INTERNAL", Message: msg, Err: err}
}

// --- ControlPlaneService ---

// ControlPlaneService provides all control plane operations.
// Handlers call its methods; business logic lives here, not in handlers.
type ControlPlaneService struct {
	Engine          *state.StateEngine
	Pool            *topology.GlobalNodePool
	SubMgr          *topology.SubscriptionManager
	Scheduler       *topology.SubscriptionScheduler
	Router          *routing.Router
	GeoIP           GeoIPService
	ProbeMgr        ProbeManager
	MatcherRuntime  *proxy.AccountMatcherRuntime
	RuntimeCfg      *atomic.Pointer[config.RuntimeConfig]
	EnvCfg          *config.EnvConfig
	EndpointRuntime EndpointRuntime
	// Intel is the facade: the authoritative intel.db store, the in-memory
	// projection and the batch job executor. The legacy Inspection, IPPure and
	// TorRegistry fields were removed in the /quality/* surface is now
	// projected from this facade (internal/service/control_plane_quality.go).
	// It is nil until is wired.
	Intel *intel.Service

	// Keys is the live key store the data plane reads. Usage, Conns and
	// Limiter are the accounting the same path consults. All four are nil in a
	// management-only deployment, and every method here treats nil as "the
	// database is the only record": the console keeps working without a data
	// plane, and there is exactly one place that knows the difference.
	Keys    *keys.Store
	Usage   *usage.Counters
	Conns   *usage.ConnRegistry
	Limiter *usage.Limiter
	// Tron reads confirmed USDT transfers for the deposit listener. It is nil
	// when no receiving address is configured, which is a supported state:
	// on-chain deposits are then simply off.
	Tron *tron.Client
	// LDC builds Linux.do Credit EasyPay checkouts and verifies their callbacks.
	// It is nil unless both EasyPay credentials are configured.
	LDC *ldc.Client
	// Logf records events a response cannot report. It is optional: nil means
	// stay quiet, and every caller has to work without it.
	Logf              func(string, ...any)
	AlertNotifier     *alerting.Notifier
	PaymentURLChecker *PaymentURLChecker
	TRXRateClient     *http.Client
	trxRateFetcher    trxRateFetcher
	trxRateMu         sync.Mutex
	depositScanMu     sync.Mutex
	configMu          sync.Mutex
	// Keep template updates and their subscription/key publication in order.
	// Otherwise a delayed apply_to_existing could undo a later emergency stop.
	planWriteMu   sync.Mutex
	configVersion int
	endpointMu    sync.RWMutex
	// keyCreateMu serialises the "read the key count, then insert" pair in
	// CreateAccessKey. The check and the insert are two statements, so two
	// creations arriving together can both pass the check and then both
	// insert, leaving the user over the plan's allowance. Nothing in the
	// access_keys table can refuse the second one - a plan limit is a value
	// inside a subscription's snapshot, not a column a unique index could
	// cover - so the mutual exclusion has to be here.
	//
	// TODO(state): this only guards the console's own process. Two panels
	// sharing one database could still exceed the limit; the honest fix is a
	// repository primitive that counts and inserts under the repository's
	// write lock, either StateRepo.InsertAccessKeyWithinLimit(key
	// model.AccessKey, limit int) or a StateRepo.WithWriteLock(fn func()
	// error) exposing the existing mutex. Until then this is the boundary of
	// what the service layer can promise.
	keyCreateMu sync.Mutex
	// userWriteMu serialises the read-decide-write sequences that touch a
	// users row: the console's status, role and password writers, second
	// factor enrolment and removal, the account PATCH and the account delete.
	// Two writers that read the same row must not both decide against it, or
	// the second write records a decision made about a row that no longer has
	// the shape the decision was made on. The last-administrator check is
	// exactly that sequence: it reads the row, counts the other active
	// administrators and then writes, so two concurrent demotions can each
	// see the other and leave no active administrator at all - a state the
	// product cannot recover from on its own (refuseIfLastAdmin, above
	// SetAccountStatus). The access-key allowance has the same shape and its
	// own mutex (keyCreateMu) for the same reason.
	//
	// It is deliberately NOT taken by RegisterTenantUser or the login path:
	// those do not read a row in order to write it back (registration inserts
	// a new one), and holding a process-wide lock across an argon2id hash on
	// a public endpoint would let anyone stall every console write with
	// registration traffic. setPassword does hash inside the lock, but only
	// for an already-authenticated caller and only against one row; the cost
	// is a bounded delay on that one account's writes.
	//
	// TODO(state): a process-level mutex only covers a deployment with one
	// writer. Two console processes sharing one database can still interleave
	// their reads and writes; that needs a database-level constraint (or a
	// repository primitive that holds its write lock across the check and
	// the write), which is beyond what the service layer can promise.
	userWriteMu sync.Mutex
	// Pepper seals and opens account secrets. It is nil when no pepper is
	// configured, which means access keys cannot be verified and a second
	// factor cannot be enrolled - but the console still works with passwords.
	Pepper *auth.Pepper
	// HashPassword is the password hasher every account write goes through.
	// It is a field rather than a direct call to auth.HashPassword so a test
	// can count (or hold up) the hashes one request costs without replacing
	// argon2id itself; nil means the real hasher. The service never changes
	// its behaviour based on it beyond calling it.
	HashPassword func(password string) (string, error)
}

// hashPassword runs the configured hasher, or the real one when a deployment
// (or a test) has not installed its own.
func (s *ControlPlaneService) hashPassword(password string) (string, error) {
	if s != nil && s.HashPassword != nil {
		return s.HashPassword(password)
	}
	return auth.HashPassword(password)
}

// InitializeLDC configures the Linux.do Credit client from the service's
// environment settings. Missing either credential is a supported disabled
// state, represented by a nil client.
func (s *ControlPlaneService) InitializeLDC() {
	if s == nil {
		return
	}
	s.LDC = nil
	if s.EnvCfg == nil {
		return
	}
	pid := strings.TrimSpace(s.EnvCfg.LDCPID)
	key := strings.TrimSpace(s.EnvCfg.LDCKey)
	if pid == "" || key == "" {
		return
	}
	s.LDC = ldc.NewClient(ldc.Config{
		PID:        pid,
		Key:        key,
		GatewayURL: strings.TrimSpace(s.EnvCfg.LDCGatewayURL),
		NotifyURL:  strings.TrimSpace(s.EnvCfg.LDCNotifyURL),
		ReturnURL:  strings.TrimSpace(s.EnvCfg.LDCReturnURL),
	})
}

// ------------------------------------------------------------------
// System Config
// ------------------------------------------------------------------

// runtimeConfigAllowedFields is the set of JSON field names that can be patched.
var runtimeConfigAllowedFields = map[string]bool{
	"node_privacy":                             true,
	"request_log_enabled":                      true,
	"reverse_proxy_log_detail_enabled":         true,
	"reverse_proxy_log_req_headers_max_bytes":  true,
	"reverse_proxy_log_req_body_max_bytes":     true,
	"reverse_proxy_log_resp_headers_max_bytes": true,
	"reverse_proxy_log_resp_body_max_bytes":    true,
	"max_consecutive_failures":                 true,
	"max_latency_test_interval":                true,
	"max_authority_latency_test_interval":      true,
	"max_egress_test_interval":                 true,
	"latency_test_url":                         true,
	"egress_trace_url":                         true,
	"latency_authorities":                      true,
	"p2c_latency_window":                       true,
	"latency_decay_window":                     true,
	"cache_flush_interval":                     true,
	"cache_flush_dirty_threshold":              true,
	"intel_enabled":                            true,
	"intel_node_workers":                       true,
	"intel_check_concurrency_per_check":        true,
	"intel_max_running_jobs":                   true,
	"intel_auto_checks":                        true,
	"intel_refresh_schedule":                   true,
	"audit_retention_days":                     true,
	"usage_retention_days":                     true,
	"purity_bands":                             true,
	"alert_usage_ratio":                        true,
	"alert_window_minutes":                     true,
	"alert_retention_days":                     true,
	"alert_telegram_enabled":                   true,
	"alert_telegram_bot_token":                 true,
	"alert_telegram_chat_id":                   true,
	"alert_disk_free_percent":                  true,
	"alert_cooldown_minutes":                   true,
	"registration_mode":                        true,
	"ldc_enabled":                              true, "ldc_gateway_url": true, "ldc_pid": true, "ldc_key": true,
	"ldc_rate": true, "ldc_notify_url": true, "ldc_return_url": true,
	"tron_deposit_enabled": true, "tron_address": true, "tron_api_key": true,
	"tron_usdt_contract": true, "tron_trx_enabled": true, "tron_trx_ratio": true,
	"tron_trx_rate_source": true,
	"tron_trx_rate":        false, "tron_trx_rate_observed_at_ns": false, "tron_trx_rate_valid_until_ns": false,
	"tron_window_minutes": true,
}

var platformPatchAllowedFields = map[string]bool{
	"name":                                 true,
	"sticky_ttl":                           true,
	"regex_filters":                        true,
	"region_filters":                       true,
	"ip_types":                             true,
	"purity_bands":                         true,
	"subscription_filters":                 true,
	"protocols":                            true,
	"reverse_proxy_miss_action":            true,
	"reverse_proxy_empty_account_behavior": true,
	"reverse_proxy_fixed_account_header":   true,
	"allocation_policy":                    true,
	"passive_circuit_breaker_disabled":     true,
	"scheduled_rotation_interval":          true,
	"scheduled_rotation_enabled":           true,
	"rotation_avoid_previous_ip":           true,
	"quality_policy":                       true,
}

var subscriptionPatchAllowedFields = map[string]bool{
	"name":                       true,
	"url":                        true,
	"content":                    true,
	"update_interval":            true,
	"enabled":                    true,
	"ephemeral":                  true,
	"incremental_alive_nodes":    true,
	"ephemeral_node_evict_delay": true,
	// the per-subscription automatic-intel switch.
	"auto_intel": true,
}

func parseRuntimeConfigPatch(patchJSON json.RawMessage, out *config.RuntimeConfig) *ServiceError {
	var rawPatch map[string]json.RawMessage
	if err := json.Unmarshal(patchJSON, &rawPatch); err != nil {
		return invalidArg("invalid JSON: " + err.Error())
	}
	if len(rawPatch) == 0 {
		return invalidArg("empty patch")
	}
	for key, raw := range rawPatch {
		if !runtimeConfigAllowedFields[key] {
			return invalidArg(fmt.Sprintf("unknown or read-only field: %q", key))
		}
		if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
			return invalidArg(fmt.Sprintf("null value not allowed for field: %q", key))
		}
		if key == "node_privacy" {
			var fields map[string]json.RawMessage
			if json.Unmarshal(raw, &fields) != nil {
				return invalidArg("node_privacy: expected object")
			}
			for name, value := range fields {
				if name != "own_cidrs" && name != "detected_ips" && name != "manual_quarantine" && name != "self_probe_url" && name != "echo_url" && name != "echo_enabled" {
					return invalidArg("node_privacy: unknown or read-only field")
				}
				if bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
					return invalidArg("node_privacy: null is not allowed")
				}
			}
		}
		if (key == "ldc_rate" || key == "tron_trx_ratio") && !exactPaymentRateJSON(raw) {
			return invalidArg(key + ": must be a positive decimal up to 1000000 that retains its exact value when stored")
		}
		if key == "tron_trx_rate_source" {
			var source string
			if err := json.Unmarshal(raw, &source); err != nil || (source != "market" && source != "fixed") {
				return invalidArg("tron_trx_rate_source: must be market or fixed")
			}
		}
	}

	dec := json.NewDecoder(bytes.NewReader(patchJSON))
	dec.DisallowUnknownFields()
	if err := dec.Decode(out); err != nil {
		return invalidArg("validation failed: " + err.Error())
	}
	out.RegistrationMode = config.RegistrationMode(strings.TrimSpace(string(out.RegistrationMode)))
	return nil
}

func copyRuntimeConfig(cfg *config.RuntimeConfig) *config.RuntimeConfig {
	if cfg == nil {
		return config.NewDefaultRuntimeConfig()
	}
	out := *cfg
	out.NodePrivacy = cfg.NodePrivacy.Clone()
	out.LatencyAuthorities = append([]string(nil), cfg.LatencyAuthorities...)
	return &out
}

// PatchRuntimeConfig applies a constrained partial patch to the runtime config.
// This is not RFC 7396 JSON Merge Patch: patch must be a non-empty object and
// null values are rejected.
// Pipeline: validate → persist → atomic swap.
func (s *ControlPlaneService) PatchRuntimeConfig(patchJSON json.RawMessage) (*config.RuntimeConfig, error) {
	if s == nil || s.Engine == nil {
		return nil, internal("no state engine", nil)
	}
	s.configMu.Lock()
	defer s.configMu.Unlock()

	// 3. Deep-copy current config → apply patch.
	var currentCfg *config.RuntimeConfig
	if s.RuntimeCfg != nil {
		currentCfg = s.RuntimeCfg.Load()
	}
	newCfg := copyRuntimeConfig(currentCfg)
	newCfg.SeedPaymentConfig(s.EnvCfg)
	if verr := parseRuntimeConfigPatch(patchJSON, newCfg); verr != nil {
		return nil, verr
	}

	for _, ip := range newCfg.NodePrivacy.ActiveIPs {
		if !slices.Contains(newCfg.NodePrivacy.DetectedIPs, ip) {
			return nil, invalidArg("node_privacy: cannot remove a currently observed own address")
		}
	}
	if err := validateRuntimeConfig(newCfg); err != nil {
		return nil, err
	}

	// Bind pre-upgrade orders to their original destination before any rotation.
	previous := s.paymentConfig()
	if previous.TronAddress != "" {
		if err := s.Engine.BindLegacyDepositTargets(previous.TronAddress, previous.TronUSDTContract); err != nil {
			return nil, internal("bind legacy deposits", err)
		}
	}
	if previous.LDCKey != "" {
		if err := s.Engine.BindLegacyLDCCredentials(previous.LDCPID, previous.LDCKey); err != nil {
			return nil, internal("bind legacy checkout credentials", err)
		}
	}

	// On process start, initialize local configVersion from persisted state
	// so PATCH keeps monotonically increasing versions across restarts.
	if s.configVersion == 0 && s.Engine != nil {
		_, persistedVersion, err := s.Engine.GetSystemConfig()
		if err != nil {
			return nil, internal("load persisted config version", err)
		}
		if persistedVersion > s.configVersion {
			s.configVersion = persistedVersion
		}
	}

	// 5. Persist.
	newVersion := s.configVersion + 1
	if err := s.Engine.SaveSystemConfig(newCfg, newVersion, time.Now().UnixNano()); err != nil {
		return nil, internal("persist config", err)
	}

	// 6. Atomic swap.
	if s.RuntimeCfg == nil {
		s.RuntimeCfg = &atomic.Pointer[config.RuntimeConfig]{}
	}
	s.RuntimeCfg.Store(newCfg)
	s.configVersion = newVersion
	if s.Pool != nil && (currentCfg == nil || currentCfg.PurityBands != newCfg.PurityBands) {
		s.Pool.RebuildAllPlatforms()
	}
	if s.Pool != nil && s.Pool.PrivacyPolicyEnabled() {
		policy, _ := node.NewPrivacyPolicy(newCfg.NodePrivacy) // validated before persistence
		s.Pool.SetPrivacyPolicy(policy)
		// The primary cache address may be IPv4 while intel already observed an
		// owned IPv6 exit. A policy edit must apply to both stored families now.
		if s.Intel != nil && s.Intel.Store() != nil {
			rows, err := s.Intel.Store().ListNodeEgress(context.Background())
			if err != nil {
				return nil, internal("apply privacy policy to measured exits", err)
			}
			for _, row := range rows {
				for _, raw := range []string{row.IPv4, row.IPv6} {
					ip, _ := netip.ParseAddr(raw)
					if policy.Denies(ip) {
						h, err := node.ParseHex(row.NodeHash)
						if err == nil {
							s.Pool.DeletePrivacyNode(h, node.PrivacyOwnAsset, "")
						}
						break
					}
				}
			}
		}
	}

	return newCfg, nil
}

// requestLogCaptureMaxBytes is the largest value accepted for the four
// `reverse_proxy_log_*_max_bytes` runtime settings.
//
// The capture buffer is allocated per in-flight proxied request
// (internal/proxy/request_log_capture.go, payloadCaptureReadCloser), so a
// value near 1 GiB would let anyone holding the admin token make every
// concurrent proxied request allocate that much heap. The shipped defaults are
// 1 KiB and the largest realistic diagnostic need is a few hundred KiB of
// request/response body, so 1 MiB is the ceiling a real operator never has to
// exceed. `0` keeps meaning "capture nothing"; negatives stay rejected.
const requestLogCaptureMaxBytes = 1 << 20

func validateRuntimeConfig(cfg *config.RuntimeConfig) *ServiceError {
	if _, err := node.NewPrivacyPolicy(cfg.NodePrivacy); err != nil {
		return invalidArg(err.Error())
	}
	if err := config.ValidateSelfProbeURL(cfg.NodePrivacy.SelfProbeURL); err != nil {
		return invalidArg(err.Error())
	}
	if err := validatePaymentConfig(cfg); err != nil {
		return err
	}
	if err := cfg.ValidateOperationalAlerts(); err != nil {
		return invalidArg(err.Error())
	}
	latencyURL := strings.TrimSpace(cfg.LatencyTestURL)
	u, verr := parseHTTPAbsoluteURL("latency_test_url", latencyURL)
	if verr != nil {
		return verr
	}
	if u.Scheme != "https" {
		return invalidArg("latency_test_url: HTTPS is required to measure the origin TLS handshake; HTTP cannot produce a routing latency sample")
	}
	latencyDomain := strings.ToLower(netutil.ExtractDomain(u.Host))
	// egress_trace_url is a single URL with no authority list to cross-check: it
	// only has to be an absolute http/https URL. An empty value is rejected so a
	// cleared field cannot silently stop the egress probe.
	if _, verr := parseHTTPAbsoluteURL("egress_trace_url", strings.TrimSpace(cfg.EgressTraceURL)); verr != nil {
		return verr
	}
	if mode := cfg.RegistrationMode; mode != "" && !mode.Valid() {
		return invalidArg("registration_mode: must be off, invite, open, or empty")
	}
	if cfg.MaxConsecutiveFailures < 0 {
		return invalidArg("max_consecutive_failures: must be non-negative")
	}
	if cfg.CacheFlushDirtyThreshold < 0 {
		return invalidArg("cache_flush_dirty_threshold: must be non-negative")
	}
	// Request log capture limits must be non-negative and bounded: the buffer
	// is per in-flight request, so the ceiling is what keeps a single runtime
	// config patch from turning into an unbounded per-request allocation.
	for _, field := range []struct {
		name  string
		value int
	}{
		{"reverse_proxy_log_req_headers_max_bytes", cfg.ReverseProxyLogReqHeadersMaxBytes},
		{"reverse_proxy_log_req_body_max_bytes", cfg.ReverseProxyLogReqBodyMaxBytes},
		{"reverse_proxy_log_resp_headers_max_bytes", cfg.ReverseProxyLogRespHeadersMaxBytes},
		{"reverse_proxy_log_resp_body_max_bytes", cfg.ReverseProxyLogRespBodyMaxBytes},
	} {
		if field.value < 0 || field.value > requestLogCaptureMaxBytes {
			return invalidArg(fmt.Sprintf(
				"%s: must be between 0 and %d", field.name, requestLogCaptureMaxBytes))
		}
	}
	minProbeInterval := 30 * time.Second
	// Probe intervals must be at least 30s.
	if time.Duration(cfg.MaxLatencyTestInterval) < minProbeInterval {
		return invalidArg("max_latency_test_interval: must be >= 30s")
	}
	if time.Duration(cfg.MaxAuthorityLatencyTestInterval) < minProbeInterval {
		return invalidArg("max_authority_latency_test_interval: must be >= 30s")
	}
	if time.Duration(cfg.MaxEgressTestInterval) < minProbeInterval {
		return invalidArg("max_egress_test_interval: must be >= 30s")
	}
	if cfg.P2CLatencyWindow < 0 {
		return invalidArg("p2c_latency_window: must be non-negative")
	}
	if cfg.LatencyDecayWindow < 0 {
		return invalidArg("latency_decay_window: must be non-negative")
	}
	minCacheFlushInterval := 5 * time.Second
	if time.Duration(cfg.CacheFlushInterval) < minCacheFlushInterval {
		return invalidArg("cache_flush_interval: must be >= 5s")
	}

	// LatencyTestURL domain must be in LatencyAuthorities.
	// If absent, append it instead of returning an error.
	if latencyDomain != "" {
		found := false
		for _, authority := range cfg.LatencyAuthorities {
			if strings.EqualFold(strings.TrimSpace(authority), latencyDomain) {
				found = true
				break
			}
		}
		if !found {
			cfg.LatencyAuthorities = append(cfg.LatencyAuthorities, latencyDomain)
		}
	}
	if verr := validateIntelConfig(cfg); verr != nil {
		return verr
	}
	if verr := validateAlertConfig(cfg); verr != nil {
		return verr
	}
	if verr := validateRetentionConfig(cfg); verr != nil {
		return verr
	}
	return nil
}

// validateRetentionConfig bounds the two log retention windows.
//
// Both are turned into a nanosecond offset and subtracted from the current time,
// so a window large enough to overflow that arithmetic lands the cutoff in the
// future and turns the next prune into a full table delete. Zero keeps its
// existing meaning of "use the shipped window"; only the upper bound is new.
func validateRetentionConfig(cfg *config.RuntimeConfig) *ServiceError {
	if cfg.AuditRetentionDays > config.MaxRetentionDays {
		return invalidArg(fmt.Sprintf("audit_retention_days: must not exceed %d", config.MaxRetentionDays))
	}
	if cfg.UsageRetentionDays > config.MaxRetentionDays {
		return invalidArg(fmt.Sprintf("usage_retention_days: must not exceed %d", config.MaxRetentionDays))
	}
	return nil
}

// validateAlertConfig bounds the usage-alert settings.
//
// A ratio has to be inside (0, 1]: zero would report every account from its
// first byte, and a ratio above one names a level that cannot be reached before
// the quota is already gone. The window and the retention are counted in minutes
// and days, and a zero in either means "no window" / "keep nothing", which is not
// a setting the scanner can act on.
//
// A value that is not a number at all never reaches this function: the patch is
// decoded into the field's own type first, so "alert_usage_ratio": "lots" fails
// as a validation error before any of this runs.
func validateAlertConfig(cfg *config.RuntimeConfig) *ServiceError {
	if cfg.AlertUsageRatio <= 0 || cfg.AlertUsageRatio > 1 {
		return invalidArg("alert_usage_ratio: must be greater than 0 and at most 1")
	}
	if cfg.AlertWindowMinutes < 1 {
		return invalidArg("alert_window_minutes: must be at least 1")
	}
	if cfg.AlertRetentionDays < 1 {
		return invalidArg("alert_retention_days: must be at least 1")
	}
	if cfg.AlertRetentionDays > config.MaxRetentionDays {
		return invalidArg(fmt.Sprintf("alert_retention_days: must not exceed %d", config.MaxRetentionDays))
	}
	return nil
}

// validateIntelConfig bounds the intel batch settings of
func validateIntelConfig(cfg *config.RuntimeConfig) *ServiceError {
	if cfg.IntelNodeWorkers < 1 || cfg.IntelNodeWorkers > jobs.MaxNodeWorkers {
		return invalidArg(fmt.Sprintf("intel_node_workers: must be between 1 and %d", jobs.MaxNodeWorkers))
	}
	if cfg.IntelMaxRunningJobs < 1 || cfg.IntelMaxRunningJobs > jobs.MaxRunningJobs {
		return invalidArg(fmt.Sprintf("intel_max_running_jobs: must be between 1 and %d", jobs.MaxRunningJobs))
	}
	if cfg.IntelCheckConcurrencyPerCheck < 1 || cfg.IntelCheckConcurrencyPerCheck > jobs.MaxCheckConcurrencyPerCheck {
		return invalidArg(fmt.Sprintf("intel_check_concurrency_per_check: must be between 1 and %d",
			jobs.MaxCheckConcurrencyPerCheck))
	}
	schedule := strings.TrimSpace(cfg.IntelRefreshSchedule)
	if schedule == "" {
		return invalidArg("intel_refresh_schedule: must not be empty")
	}
	if _, err := cron.ParseStandard(schedule); err != nil {
		return invalidArg("intel_refresh_schedule: " + err.Error())
	}
	return nil
}

// logf reports one event the request cannot carry, such as a data-plane publish
// that failed after a charge was already committed. A nil logger stays silent,
// which is what the management-only deployments and the tests use.
func (s *ControlPlaneService) logf(format string, args ...any) {
	if s == nil || s.Logf == nil {
		return
	}
	s.Logf(format, args...)
}
