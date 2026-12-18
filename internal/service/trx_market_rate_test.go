package service

import (
	"context"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestSelfDepositInfoMarketQuoteIsFreshAndExpiryIsVisible(t *testing.T) {
	h := newPatchHarness(t)
	patchPayments(t, h.cp, map[string]any{"tron_deposit_enabled": true, "tron_address": testUSDTAddress, "tron_trx_enabled": true, "tron_trx_rate_source": "market"})
	var calls atomic.Int32
	h.cp.TRXRateClient = &http.Client{Transport: roundTripperFunc(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		if r.URL.Query().Get("symbol") != "TRXUSDT" {
			t.Fatalf("requested symbol = %q", r.URL.Query().Get("symbol"))
		}
		return &http.Response{StatusCode: http.StatusOK, Body: ioNopCloser(`{"symbol":"TRXUSDT","price":"0.2999"}`), Header: make(http.Header)}, nil
	})}

	info := h.cp.SelfDepositInfo()
	if info.TRXRatio != 0.2999 || info.TRXRateObservedAtNs <= 0 || info.TRXRateValidUntilNs <= info.TRXRateObservedAtNs {
		t.Fatalf("fresh quote missing or invalid: %+v", info)
	}
	if again := h.cp.SelfDepositInfo(); again.TRXRatio != info.TRXRatio || calls.Load() != 1 {
		t.Fatalf("cached quote changed or refetched: first=%+v again=%+v calls=%d", info, again, calls.Load())
	}

	stale := *h.runtimeCfg.Load()
	stale.TronTRXRateValidUntilNs = time.Now().Add(-time.Second).UnixNano()
	h.runtimeCfg.Store(&stale)
	h.cp.TRXRateClient = &http.Client{Transport: roundTripperFunc(func(*http.Request) (*http.Response, error) {
		return nil, context.DeadlineExceeded
	})}
	if got := h.cp.SelfDepositInfo(); got.TRXRatio != 0 {
		t.Fatalf("expired quote remains advertised after refresh failure: %+v", got)
	}

	user := createDepositUser(t, h.cp, "expired-market-rate")
	if _, err := h.cp.SelfDeposit(user, 1_000_000, time.Now().UnixNano(), "trx"); err == nil {
		t.Fatal("TRX intent accepted without a fresh market quote")
	}
}

func TestMarketQuoteFetchDoesNotBlockRuntimeConfigPatch(t *testing.T) {
	h := newPatchHarness(t)
	started := make(chan struct{})
	release := make(chan struct{})
	h.cp.trxRateFetcher = func(context.Context) (trxMarketQuote, error) {
		close(started)
		<-release
		return trxMarketQuote{Symbol: "TRXUSDT", Price: "0.2999"}, nil
	}

	rateDone := make(chan error, 1)
	go func() {
		_, err := h.cp.trxMarketRate(context.Background(), time.Now().UTC())
		rateDone <- err
	}()
	<-started

	patchDone := make(chan error, 1)
	go func() {
		_, err := h.cp.PatchRuntimeConfig([]byte(`{"request_log_enabled":false}`))
		patchDone <- err
	}()
	select {
	case err := <-patchDone:
		if err != nil {
			close(release)
			t.Fatalf("patch while market fetch was in flight: %v", err)
		}
	case <-time.After(time.Second):
		close(release)
		t.Fatal("slow market quote fetch blocked an unrelated runtime config patch")
	}

	close(release)
	if err := <-rateDone; err != nil {
		t.Fatalf("refresh market quote: %v", err)
	}
	cfg := h.runtimeCfg.Load()
	if cfg.RequestLogEnabled || cfg.TronTRXRate != 0.2999 {
		t.Fatalf("quote cache update lost config fields or rate: request_log_enabled=%v rate=%v", cfg.RequestLogEnabled, cfg.TronTRXRate)
	}
}

func TestTRXIntentLocksRateAndUnifiedUSDTBalance(t *testing.T) {
	h := newPatchHarness(t)
	cp := h.cp
	patchPayments(t, cp, map[string]any{"tron_deposit_enabled": true, "tron_address": testUSDTAddress, "tron_trx_enabled": true, "tron_trx_rate_source": "market"})
	cp.trxRateFetcher = func(context.Context) (trxMarketQuote, error) {
		return trxMarketQuote{Symbol: "TRXUSDT", Price: "0.2999"}, nil
	}
	user := createDepositUser(t, cp, "market-priced-trx")
	intent, err := cp.SelfDeposit(user, 50_000_000, time.Now().UnixNano(), "trx")
	if err != nil {
		t.Fatal(err)
	}
	if intent.Currency != "trx" || intent.Rate != 0.2999 || intent.CreditMicro == 0 || intent.AmountMicro == 0 || intent.RateValidUntilNs <= intent.RateObservedAtNs {
		t.Fatalf("market quote terms not locked on intent: %+v", intent)
	}
	patchPayments(t, cp, map[string]any{"tron_trx_rate_source": "fixed", "tron_trx_ratio": 0.9})
	stored, err := cp.SelfDepositIntent(user, intent.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.Rate != intent.Rate || stored.CreditMicro != intent.CreditMicro || stored.AmountMicro != intent.AmountMicro || stored.RateValidUntilNs != intent.RateValidUntilNs {
		t.Fatalf("existing intent changed after rate rotation: before=%+v after=%+v", intent, stored)
	}
}

type roundTripperFunc func(*http.Request) (*http.Response, error)

func (f roundTripperFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func ioNopCloser(s string) io.ReadCloser { return io.NopCloser(strings.NewReader(s)) }
func TestTRXMarketRateCacheUpdateWaitsForRuntimeConfigPatch(t *testing.T) {
	h := newPatchHarness(t)
	initial := h.runtimeCfg.Load()
	h.cp.configMu.Lock()
	patched := copyRuntimeConfig(initial)
	patched.RequestLogEnabled = false
	h.runtimeCfg.Store(patched)

	updated := make(chan struct{})
	go func() {
		h.cp.cacheTRXMarketRate(trxMarketRateSnapshot{
			Rate:       0.2999,
			ObservedAt: time.Unix(100, 0).UTC(),
			ValidUntil: time.Unix(220, 0).UTC(),
		})
		close(updated)
	}()
	select {
	case <-updated:
		h.cp.configMu.Unlock()
		t.Fatal("market rate update bypassed runtime config synchronization")
	case <-time.After(20 * time.Millisecond):
	}
	h.cp.configMu.Unlock()

	select {
	case <-updated:
	case <-time.After(time.Second):
		t.Fatal("market rate update remained blocked after runtime config patch")
	}
	got := h.runtimeCfg.Load()
	if got.RequestLogEnabled || got.TronTRXRate != 0.2999 {
		t.Fatalf("market rate update lost patched fields or rate: request_log_enabled=%v rate=%v", got.RequestLogEnabled, got.TronTRXRate)
	}
}
