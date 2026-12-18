// Package intel owns the persistent intel.db store, the in-memory projection it
// feeds, and the batch job system.
package intel

import (
	"context"
	"encoding/json"
	"math"
	"net/netip"
	"strings"
	"sync"
	"time"

	"prism/internal/intel/assess"
	"prism/internal/intel/store"
	"prism/internal/quality"
)

// Band codes used by AssessmentLite.
const (
	BandUnknown uint8 = iota
	BandExcellent
	BandClean
	BandFair
	BandMixed
	BandPoor
)

// Confidence codes used by AssessmentLite.
const (
	ConfidenceNone uint8 = iota
	ConfidenceLow
	ConfidenceMedium
	ConfidenceHigh
)

// Verdict codes used by AssessmentLite.
const (
	VerdictPending uint8 = iota
	VerdictFavorable
	VerdictCaution
	VerdictIncomplete
	VerdictReview
	VerdictConflicting
	VerdictHighRisk
)

// IP type codes used by AssessmentLite.
const (
	IPTypeUnknown uint8 = iota
	IPTypeResidential
	IPTypeMobile
	IPTypeBusiness
	IPTypeWireless
	IPTypeDatacenter
	IPTypeNonResidential
	IPTypeConflicting
)

// Assessment state codes used by AssessmentLite. They mirror the
// stored ip_assessment.state values, so the node list can report pending vs
// unsupported without reading the database.
const (
	StatePending uint8 = iota
	StateValid
	StateUnsupported
)

// Assessment flag bits. The routing admission path only needs a
// bitmask, so the projection keeps 16 bits per IP instead of the full reasons.
// The bits are aliases of the scorer's flags so the projection and prism-purity-v2
// can never drift apart.
const (
	FlagCompromised   uint16 = uint16(assess.FlagCompromised)
	FlagTor           uint16 = uint16(assess.FlagTor)
	FlagVPN           uint16 = uint16(assess.FlagVPN)
	FlagProxy         uint16 = uint16(assess.FlagProxy)
	FlagScraper       uint16 = uint16(assess.FlagScraper)
	FlagAbuse         uint16 = uint16(assess.FlagAbuse)
	FlagAnonymous     uint16 = uint16(assess.FlagAnonymous)
	FlagHosting       uint16 = uint16(assess.FlagHosting)
	FlagDNSBL         uint16 = uint16(assess.FlagDNSBL)
	FlagAttackHistory uint16 = uint16(assess.FlagAttackHistory)
)

// flagNames maps each bit to its stable API name.
var flagNames = []struct {
	Bit  uint16
	Name string
}{
	{FlagCompromised, "compromised"},
	{FlagTor, "tor"},
	{FlagVPN, "vpn"},
	{FlagProxy, "proxy"},
	{FlagScraper, "scraper"},
	{FlagAbuse, "abuse"},
	{FlagAnonymous, "anonymous"},
	{FlagHosting, "hosting"},
	{FlagDNSBL, "dnsbl"},
	{FlagAttackHistory, "attack_history"},
}

// FlagNames renders a flag bitmask as the API string list.
func FlagNames(flags uint16) []string {
	out := make([]string, 0, len(flagNames))
	for _, entry := range flagNames {
		if flags&entry.Bit != 0 {
			out = append(out, entry.Name)
		}
	}
	return out
}

// FlagFromName maps an API flag name to its bit, or 0 when unknown.
func FlagFromName(name string) uint16 {
	for _, entry := range flagNames {
		if entry.Name == name {
			return entry.Bit
		}
	}
	return 0
}

var bandCodes = map[string]uint8{
	"unknown": BandUnknown, "excellent": BandExcellent, "clean": BandClean,
	"fair": BandFair, "mixed": BandMixed, "poor": BandPoor,
}

var bandNames = []string{"unknown", "excellent", "clean", "fair", "mixed", "poor"}

var confidenceCodes = map[string]uint8{
	"none": ConfidenceNone, "low": ConfidenceLow,
	"medium": ConfidenceMedium, "high": ConfidenceHigh,
}

var confidenceNames = []string{"none", "low", "medium", "high"}

var verdictCodes = map[string]uint8{
	"pending": VerdictPending, "favorable": VerdictFavorable, "caution": VerdictCaution,
	"incomplete": VerdictIncomplete, "review": VerdictReview,
	"conflicting": VerdictConflicting, "high_risk": VerdictHighRisk,
}

var verdictNames = []string{"pending", "favorable", "caution", "incomplete", "review", "conflicting", "high_risk"}

var ipTypeCodes = map[string]uint8{
	"unknown": IPTypeUnknown, "residential": IPTypeResidential, "mobile": IPTypeMobile,
	"business": IPTypeBusiness, "wireless": IPTypeWireless, "datacenter": IPTypeDatacenter,
	"non_residential": IPTypeNonResidential, "conflicting": IPTypeConflicting,
}

var ipTypeNames = []string{"unknown", "residential", "mobile", "business", "wireless", "datacenter", "non_residential", "conflicting"}

var stateCodes = map[string]uint8{
	"pending": StatePending, "valid": StateValid, "unsupported": StateUnsupported,
}

var stateNames = []string{"pending", "valid", "unsupported"}

// BandCode encodes a purity band name; unknown values become BandUnknown.
func BandCode(name string) uint8 { return codeOf(bandCodes, name) }

// BandName decodes a purity band code.
func BandName(code uint8) string { return nameOf(bandNames, code) }

// ConfidenceCode encodes a confidence name.
func ConfidenceCode(name string) uint8 { return codeOf(confidenceCodes, name) }

// ConfidenceName decodes a confidence code.
func ConfidenceName(code uint8) string { return nameOf(confidenceNames, code) }

// VerdictCode encodes a verdict name.
func VerdictCode(name string) uint8 { return codeOf(verdictCodes, name) }

// VerdictName decodes a verdict code.
func VerdictName(code uint8) string { return nameOf(verdictNames, code) }

// VerdictValues returns every verdict name, in code order. The API filter
// vocabulary is built from it, so validation can never drift from the
// projection.
func VerdictValues() []string { return append([]string(nil), verdictNames...) }

// IPTypeCode encodes an IP type name.
func IPTypeCode(name string) uint8 { return codeOf(ipTypeCodes, name) }

// IPTypeName decodes an IP type code.
func IPTypeName(code uint8) string { return nameOf(ipTypeNames, code) }

// StateCode encodes an assessment state name; unknown values become StatePending.
func StateCode(name string) uint8 { return codeOf(stateCodes, name) }

// StateName decodes an assessment state code.
func StateName(code uint8) string { return nameOf(stateNames, code) }

func codeOf(table map[string]uint8, name string) uint8 {
	if code, ok := table[strings.ToLower(strings.TrimSpace(name))]; ok {
		return code
	}
	return 0
}

func nameOf(names []string, code uint8) string {
	if int(code) < len(names) {
		return names[code]
	}
	return names[0]
}

// AssessmentLite is the in-memory projection of one ip_assessment row. Score is
// -1 when the purity score is NULL and Native is -1 when it is unknown.
//
// Score, Band, Verdict, IPType, Confidence, Native, Flags, ValidUntil and
// ComputedAt are the compact subset the routing admission path reads. State and
// the row-level display facts (ASN, AS org, country, city) travel with them so
// can render a node's assessment without a database read on the request
// path.
type AssessmentLite struct {
	ReasonsJSON     string
	FactsJSON       string
	NextFieldExpiry int64
	Score           int8
	Band            uint8
	Verdict         uint8
	IPType          uint8
	Confidence      uint8
	State           uint8
	Native          int8
	Flags           uint16
	ASN             int32
	ASOrg           string
	Country         string
	City            string
	ValidUntil      int64
	ComputedAt      int64
}

// ScoreValue returns the purity score pointer (nil when unknown).
func (a AssessmentLite) ScoreValue() *int {
	if a.Score < 0 || a.Score > 100 {
		return nil
	}
	v := int(a.Score)
	return &v
}

// NativeValue returns the native flag pointer (nil when unknown).
func (a AssessmentLite) NativeValue() *bool {
	switch a.Native {
	case 0:
		v := false
		return &v
	case 1:
		v := true
		return &v
	default:
		return nil
	}
}

// ASNValue returns the autonomous system number, or 0 when it is unknown.
func (a AssessmentLite) ASNValue() int {
	if a.ASN <= 0 {
		return 0
	}
	return int(a.ASN)
}

// StateName returns the projection state as its API name.
func (a AssessmentLite) StateName() string { return StateName(a.State) }

// Valid reports whether the assessment is still valid at nowNs.
func (a AssessmentLite) Valid(nowNs int64) bool {
	return a.ValidUntil > nowNs
}

// AssessmentLiteFromRow converts a stored assessment into its projection.
func AssessmentLiteFromRow(row store.Assessment, configured ...quality.Bands) AssessmentLite {
	bands := quality.DefaultBands()
	if len(configured) > 0 {
		bands = configured[0]
	}
	lite := AssessmentLite{
		Score:      -1,
		Band:       BandUnknown,
		Verdict:    VerdictCode(row.Verdict),
		IPType:     IPTypeCode(row.IPType),
		Confidence: ConfidenceCode(row.Confidence),
		State:      StateCode(row.State),
		Native:     -1,
		Flags:      uint16(row.Flags),
		ASOrg:      row.ASOrg,
		Country:    row.Country,
		City:       row.City,
		ValidUntil: row.ValidUntilNs,
		ComputedAt: row.ComputedAtNs,
	}
	lite.ReasonsJSON = row.ReasonsJSON
	var detail componentsBlob
	_ = json.Unmarshal([]byte(row.ComponentsJSON), &detail)
	lite.FactsJSON = marshalJSON(detail.Facts)
	for _, f := range detail.Facts {
		if f.ValidUntil != nil && (lite.NextFieldExpiry == 0 || f.ValidUntil.UnixNano() < lite.NextFieldExpiry) {
			lite.NextFieldExpiry = f.ValidUntil.UnixNano()
		}
		for _, o := range f.Observations {
			if lite.NextFieldExpiry == 0 || o.ValidUntil.UnixNano() < lite.NextFieldExpiry {
				lite.NextFieldExpiry = o.ValidUntil.UnixNano()
			}
		}
	}
	if score := row.ScoreOrNil(); row.Profile == assess.Profile && row.State == "valid" && score != nil && *score >= 0 && *score <= 100 {
		lite.Score = int8(*score)
	}
	if row.Profile != assess.Profile {
		lite.State = StatePending
		lite.ReasonsJSON = marshalJSON([]string{"ASSESSMENT_PROFILE_OBSOLETE"})
		lite.FactsJSON = marshalJSON(map[string]quality.Fact{"purity": quality.PurityDiagnostic("ASSESSMENT_PROFILE_OBSOLETE")})
	}
	lite.Band = BandCode(bands.Name(lite.ScoreValue()))
	if lite.ScoreValue() == nil && lite.Verdict == VerdictFavorable {
		lite.Verdict = VerdictPending
	}
	if native := row.NativeOrNil(); native != nil {
		lite.Native = int8(*native)
	}
	if asn := row.ASNOrNil(); asn != nil && *asn > 0 && *asn <= math.MaxInt32 {
		lite.ASN = int32(*asn)
	}
	return lite
}

// FactValues returns a detached map: callers cannot mutate the routing snapshot.
func (a AssessmentLite) FactValues() map[string]quality.Fact {
	out := map[string]quality.Fact{}
	_ = json.Unmarshal([]byte(a.FactsJSON), &out)
	if out == nil {
		out = map[string]quality.Fact{}
	}
	return out
}

// Current removes expired values at the read boundary, before the next sweep.
// Each network field has its own TTL; an auxiliary TTL never expires purity.
func (a AssessmentLite) Current(now time.Time) AssessmentLite {
	if a.Valid(now.UnixNano()) && (a.NextFieldExpiry == 0 || a.NextFieldExpiry > now.UnixNano()) {
		return a
	}
	facts := a.FactValues()
	auxiliaryExpired := false
	for key, f := range facts {
		if strings.HasPrefix(key, "flag:") {
			var current []quality.FieldObservation
			for _, o := range f.Observations {
				if now.Before(o.ValidUntil) {
					current = append(current, o)
				} else {
					auxiliaryExpired = true
				}
			}
			if len(current) > 0 {
				f.Observations = current
				first := current[0]
				f.Provider = first.Provider
				f.ObservedAt = &first.ObservedAt
				f.ValidUntil = &first.ValidUntil
				facts[key] = f
				continue
			}
			a.Flags &^= FlagFromName(strings.TrimPrefix(key, "flag:"))
		}
		expired := f.ValidUntil != nil && !now.Before(*f.ValidUntil)
		for _, o := range f.Observations {
			expired = expired || !now.Before(o.ValidUntil)
		}
		if !expired || (f.State != "known" && f.State != "conflicting") {
			continue
		}
		f.State = "stale"
		f.Cause = "EVIDENCE_EXPIRED"
		f.Explanation = "字段证据已过期。"
		f.Action = "刷新该字段来源后重新评估。"
		facts[key] = f
		switch key {
		case "network_type":
			auxiliaryExpired = true
			a.IPType = IPTypeUnknown
		case "asn":
			a.ASN = 0
		case "as_org":
			a.ASOrg = ""
		case "country":
			a.Country = ""
		case "city":
			a.City = ""
		case "native":
			a.Native = -1
		}
	}
	if auxiliaryExpired && a.ScoreValue() != nil {
		a.Verdict = VerdictIncomplete
		if a.Flags&(FlagCompromised|FlagTor) != 0 || a.Score < 60 {
			a.Verdict = VerdictHighRisk
		} else if a.IPType == IPTypeConflicting {
			a.Verdict = VerdictConflicting
		} else if a.Flags&(FlagProxy|FlagVPN|FlagScraper|FlagAnonymous|FlagAbuse|FlagDNSBL|FlagAttackHistory) != 0 {
			a.Verdict = VerdictReview
		}
	}
	if !a.Valid(now.UnixNano()) {
		a.Score = -1
		a.Band = BandUnknown
		a.State = StatePending
		f := quality.PurityDiagnostic("EVIDENCE_EXPIRED")
		old := facts["purity"]
		f.ObservedAt = old.ObservedAt
		f.ValidUntil = old.ValidUntil
		f.FraudScore = old.FraudScore
		facts["purity"] = f
		a.ReasonsJSON = marshalJSON(append(a.ReasonValues(), "EVIDENCE_EXPIRED"))
	}
	if a.ScoreValue() == nil && a.Verdict == VerdictFavorable {
		a.Verdict = VerdictPending
	}
	a.FactsJSON = marshalJSON(facts)
	return a
}

// OutcomeLite is the projection of one node_checks row.
type OutcomeLite struct {
	Outcome      uint8
	CheckVersion int
	EgressIP     string
	ValidUntil   int64
	ObservedAt   int64
}

// Check outcome codes.
const (
	OutcomeUnknown uint8 = iota
	OutcomeAvailable
	OutcomeBlocked
	OutcomeRegionLimited
	OutcomeCaptcha
	OutcomeError
)

var outcomeCodes = map[string]uint8{
	"unknown": OutcomeUnknown, "available": OutcomeAvailable, "blocked": OutcomeBlocked,
	"region_limited": OutcomeRegionLimited, "captcha": OutcomeCaptcha, "error": OutcomeError,
}

var outcomeNames = []string{"unknown", "available", "blocked", "region_limited", "captcha", "error"}

// OutcomeCode encodes a check outcome name.
func OutcomeCode(name string) uint8 { return codeOf(outcomeCodes, name) }

// OutcomeName decodes a check outcome code.
func OutcomeName(code uint8) string { return nameOf(outcomeNames, code) }

// OutcomeValues returns every check outcome name, in code order. The API
// `check=<id>:<outcome>` filter is validated against it.
func OutcomeValues() []string { return append([]string(nil), outcomeNames...) }

// Valid reports whether the check result is still valid at nowNs.
func (o OutcomeLite) Valid(nowNs int64) bool { return o.ValidUntil > nowNs }

// SnapshotReader is the read-only view the routing admission path and the node
// list use. It never touches the database.
type SnapshotReader interface {
	Assessment(ip netip.Addr) (AssessmentLite, bool)
	CheckOutcome(nodeHash, checkID string) (OutcomeLite, bool)
}

// SnapshotSource loads the full projection from the authoritative store.
type SnapshotSource interface {
	ListAllAssessments(ctx context.Context) ([]store.Assessment, error)
	ListAllNodeChecks(ctx context.Context) ([]store.NodeCheck, error)
}

// Snapshot is the in-memory projection of ip_assessment and node_checks. It is
// only a cache: every entry can be rebuilt from intel.db on restart.
type Snapshot struct {
	// Installed before publication; reads the current atomic runtime settings.
	Bands                  func() quality.Bands
	deletedNodes           map[string]bool
	PrivacyIPDeleted       func(string) bool // publication-only DB check; never used by routing
	mu                     sync.RWMutex
	assessments            map[netip.Addr]AssessmentLite
	checks                 map[string]map[string]OutcomeLite
	checkVersions          map[string]int
	checkVersionGeneration uint64
	checkVersionSource     snapshotCheckVersionSource
	measurements           map[string]store.MeasurementStatus
}

// NewSnapshot returns an empty projection.
func NewSnapshot() *Snapshot {
	return &Snapshot{
		assessments:   make(map[netip.Addr]AssessmentLite),
		checks:        make(map[string]map[string]OutcomeLite),
		checkVersions: make(map[string]int),
		measurements:  make(map[string]store.MeasurementStatus),
	}
}

// LoadFrom rebuilds the projection from the store. It replaces the current
// contents atomically so readers never observe a half-loaded cache.
func (s *Snapshot) LoadFrom(ctx context.Context, src SnapshotSource) error {
	if s == nil || src == nil {
		return nil
	}
	assessments, err := src.ListAllAssessments(ctx)
	if err != nil {
		return err
	}
	checks, err := src.ListAllNodeChecks(ctx)
	if err != nil {
		return err
	}
	measurements := map[string]store.MeasurementStatus{}
	if source, ok := src.(interface {
		ListAllMeasurementStates(context.Context) (map[string]store.MeasurementStatus, error)
	}); ok {
		measurements, err = source.ListAllMeasurementStates(ctx)
		if err != nil {
			return err
		}
	}

	nextAssessments := make(map[netip.Addr]AssessmentLite, len(assessments))
	for _, row := range assessments {
		ip, err := netip.ParseAddr(row.IP)
		if err != nil {
			continue
		}
		nextAssessments[ip.Unmap()] = AssessmentLiteFromRow(row, quality.DefaultBands())
	}
	nextChecks := make(map[string]map[string]OutcomeLite)
	for _, row := range checks {
		entry, ok := nextChecks[row.NodeHash]
		if !ok {
			entry = make(map[string]OutcomeLite)
			nextChecks[row.NodeHash] = entry
		}
		entry[row.CheckID] = OutcomeLite{
			Outcome:      OutcomeCode(row.Outcome),
			CheckVersion: row.CheckVersion,
			EgressIP:     row.EgressIP,
			ValidUntil:   row.ValidUntilNs,
			ObservedAt:   row.ObservedAtNs,
		}
	}

	s.mu.Lock()
	s.assessments = nextAssessments
	s.checks = nextChecks
	if s.checkVersions == nil {
		s.checkVersions = make(map[string]int)
	}
	s.measurements = measurements
	s.mu.Unlock()
	return nil
}

// SetAssessment updates one projected assessment after a successful write.
func (s *Snapshot) SetAssessment(ip netip.Addr, lite AssessmentLite) {
	if s == nil || !ip.IsValid() {
		return
	}
	s.mu.Lock()
	if s.PrivacyIPDeleted != nil && s.PrivacyIPDeleted(ip.String()) {
		s.mu.Unlock()
		return
	}
	s.assessments[ip.Unmap()] = lite
	s.mu.Unlock()
}

// SetAssessmentFromRow projects and stores one assessment row.
func (s *Snapshot) SetAssessmentFromRow(row store.Assessment) {
	ip, err := netip.ParseAddr(row.IP)
	if err != nil {
		return
	}
	s.SetAssessment(ip, AssessmentLiteFromRow(row, quality.DefaultBands()))
}

// SetCheck updates one projected check result.
func (s *Snapshot) SetCheck(nodeHash, checkID string, lite OutcomeLite) {
	if s == nil || nodeHash == "" || checkID == "" {
		return
	}
	s.mu.Lock()
	if s.deletedNodes[nodeHash] {
		s.mu.Unlock()
		return
	}
	entry, ok := s.checks[nodeHash]
	if !ok {
		entry = make(map[string]OutcomeLite)
		s.checks[nodeHash] = entry
	}
	entry[checkID] = lite
	s.mu.Unlock()
}

// SetCheckVersions replaces the active rule versions used for unlock eligibility.
func (s *Snapshot) SetCheckVersions(versions map[string]int) {
	if s == nil {
		return
	}
	copyVersions := make(map[string]int, len(versions))
	for id, version := range versions {
		if id != "" && version > 0 {
			copyVersions[id] = version
		}
	}
	s.mu.Lock()
	s.checkVersions = copyVersions
	s.checkVersionSource = nil
	s.checkVersionGeneration++
	s.mu.Unlock()
}

// CurrentCheckVersions returns the active rule versions.
func (s *Snapshot) CurrentCheckVersions() map[string]int {
	versions, _ := s.CurrentCheckVersionSnapshot()
	return versions
}

// CurrentCheckVersionSnapshot captures the active enabled versions and their
// publication generation. Production sources publish an immutable in-memory
// snapshot; legacy test sources are observed and assigned a local generation.
func (s *Snapshot) CurrentCheckVersionSnapshot() (map[string]int, uint64) {
	if s == nil {
		return nil, 0
	}
	s.mu.RLock()
	source := s.checkVersionSource
	versions := cloneSnapshotCheckVersions(s.checkVersions)
	generation := s.checkVersionGeneration
	s.mu.RUnlock()
	if stateSource, ok := source.(snapshotCheckVersionStateSource); ok {
		current, currentGeneration := stateSource.CheckVersionSnapshot()
		return cloneSnapshotCheckVersions(current), currentGeneration
	}
	if source != nil {
		return s.observeLegacyCheckVersions(source.CheckVersionsSnapshot())
	}
	return versions, generation
}

type snapshotCheckVersionSource interface{ CheckVersionsSnapshot() map[string]int }
type snapshotCheckVersionStateSource interface {
	CheckVersionSnapshot() (map[string]int, uint64)
}

func cloneSnapshotCheckVersions(versions map[string]int) map[string]int {
	copyVersions := make(map[string]int, len(versions))
	for id, version := range versions {
		copyVersions[id] = version
	}
	return copyVersions
}

func (s *Snapshot) observeLegacyCheckVersions(versions map[string]int) (map[string]int, uint64) {
	copyVersions := cloneSnapshotCheckVersions(versions)
	s.mu.Lock()
	if !sameCheckVersions(s.checkVersions, copyVersions) {
		s.checkVersions = copyVersions
		s.checkVersionGeneration++
	}
	current := cloneSnapshotCheckVersions(s.checkVersions)
	generation := s.checkVersionGeneration
	s.mu.Unlock()
	return current, generation
}

func sameCheckVersions(left, right map[string]int) bool {
	if len(left) != len(right) {
		return false
	}
	for id, version := range left {
		if right[id] != version {
			return false
		}
	}
	return true
}

func (s *Snapshot) SetCheckEngine(engine snapshotCheckVersionSource) {
	if s == nil {
		return
	}
	if engine == nil {
		s.SetCheckVersions(nil)
		return
	}
	var versions map[string]int
	var generation uint64
	if stateSource, ok := engine.(snapshotCheckVersionStateSource); ok {
		versions, generation = stateSource.CheckVersionSnapshot()
	} else {
		versions = engine.CheckVersionsSnapshot()
	}
	copyVersions := make(map[string]int, len(versions))
	for id, version := range versions {
		if id != "" && version > 0 {
			copyVersions[id] = version
		}
	}
	s.mu.Lock()
	s.checkVersions = copyVersions
	if generation > 0 {
		s.checkVersionGeneration = generation
	} else {
		s.checkVersionGeneration++
	}
	s.checkVersionSource = engine
	s.mu.Unlock()
}

// CheckRuleVersionGenerationCurrent reports whether the runtime's published
// rule generation still equals the generation captured by an admission pass.
func (s *Snapshot) CheckRuleVersionGenerationCurrent(generation uint64) bool {
	if s == nil || generation == 0 {
		return false
	}
	_, current := s.CurrentCheckVersionSnapshot()
	return current == generation
}

// CheckRuleVersionsCurrent reports whether the caller's active rule snapshot still matches the projection.
func (s *Snapshot) CheckRuleVersionsCurrent(versions map[string]int) bool {
	if s == nil {
		return false
	}
	current := s.CurrentCheckVersions()
	if len(versions) != len(current) {
		return false
	}
	for id, version := range versions {
		if current[id] != version {
			return false
		}
	}
	return true
}

// CurrentNodeChecks returns only available results valid for the node's current
// egress and check-rule versions. Stored diagnostics remain unchanged.
func (s *Snapshot) CurrentNodeChecks(nodeHash string, currentEgress netip.Addr, versions map[string]int, now time.Time) map[string]OutcomeLite {
	if !s.CheckRuleVersionsCurrent(versions) {
		return nil
	}
	all := s.NodeCheckOutcomes(nodeHash)
	if len(all) == 0 || !currentEgress.IsValid() {
		return nil
	}
	currentEgress = currentEgress.Unmap()
	out := make(map[string]OutcomeLite)
	for id, check := range all {
		if check.Outcome != OutcomeAvailable || !check.Valid(now.UnixNano()) {
			continue
		}
		version, ok := versions[id]
		if !ok || version <= 0 || check.CheckVersion != version {
			continue
		}
		testedEgress, err := netip.ParseAddr(check.EgressIP)
		if err != nil || testedEgress.Unmap() != currentEgress {
			continue
		}
		out[id] = check
	}
	if !s.CheckRuleVersionsCurrent(versions) {
		return nil
	}
	return out
}

// DeleteNodeChecks drops every projected check of one node.
func (s *Snapshot) DeleteNodeChecks(nodeHash string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	delete(s.checks, nodeHash)
	s.mu.Unlock()
}

// Assessment returns the projected assessment of an IP.
func (s *Snapshot) Assessment(ip netip.Addr) (AssessmentLite, bool) {
	if s == nil || !ip.IsValid() {
		return AssessmentLite{}, false
	}
	s.mu.RLock()
	lite, ok := s.assessments[ip.Unmap()]
	s.mu.RUnlock()
	bands := quality.DefaultBands()
	if s.Bands != nil {
		bands = s.Bands()
	}
	lite.Band = BandCode(bands.Name(lite.ScoreValue()))
	if lite.ScoreValue() == nil && lite.Verdict == VerdictFavorable {
		lite.Verdict = VerdictPending
	}
	return lite, ok
}

// CheckOutcome returns the projected check result of one node.
func (s *Snapshot) CheckOutcome(nodeHash, checkID string) (OutcomeLite, bool) {
	if s == nil {
		return OutcomeLite{}, false
	}
	s.mu.RLock()
	entry, ok := s.checks[nodeHash]
	if !ok {
		s.mu.RUnlock()
		return OutcomeLite{}, false
	}
	lite, ok := entry[checkID]
	s.mu.RUnlock()
	return lite, ok
}

// NodeCheckOutcomes returns a copy of every check result of one node.
func (s *Snapshot) NodeCheckOutcomes(nodeHash string) map[string]OutcomeLite {
	if s == nil {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	entry := s.checks[nodeHash]
	if len(entry) == 0 {
		return nil
	}
	out := make(map[string]OutcomeLite, len(entry))
	for id, lite := range entry {
		out[id] = lite
	}
	return out
}

// Len reports the number of projected assessments and nodes with checks.
func (s *Snapshot) Len() (assessments, nodesWithChecks int) {
	if s == nil {
		return 0, 0
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.assessments), len(s.checks)
}

// Clear empties the projection.
func (s *Snapshot) Clear() {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.assessments = make(map[netip.Addr]AssessmentLite)
	s.checks = make(map[string]map[string]OutcomeLite)
	s.measurements = make(map[string]store.MeasurementStatus)
	s.mu.Unlock()
}

var _ SnapshotReader = (*Snapshot)(nil)

func (a AssessmentLite) ReasonValues() []string {
	out := []string{}
	_ = json.Unmarshal([]byte(a.ReasonsJSON), &out)
	return out
}
