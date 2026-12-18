package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"prism/internal/config"
)

const (
	trxMarketRateURL      = "https://data-api.binance.vision/api/v3/ticker/price"
	trxMarketRateFreshFor = 2 * time.Minute
	trxMarketRateMaxAge   = 5 * time.Minute
	trxMarketRateMaxBody  = 4096
)

type trxMarketQuote struct {
	Symbol string `json:"symbol"`
	Price  string `json:"price"`
}
type trxRateFetcher func(context.Context) (trxMarketQuote, error)
type trxMarketRateSnapshot struct {
	Rate                   float64
	ObservedAt, ValidUntil time.Time
}

func (s *ControlPlaneService) fetchTRXRate(ctx context.Context) (trxMarketQuote, error) {
	if s != nil && s.trxRateFetcher != nil {
		return s.trxRateFetcher(ctx)
	}
	if s != nil {
		return fetchTRXUSDTQuote(ctx, s.TRXRateClient)
	}
	return fetchTRXUSDTQuote(ctx, nil)
}

// trxMarketRate refreshes on demand, caches only fresh quotes and records the
// quote in runtime config so new intents lock the exact rate and expiry.
func (s *ControlPlaneService) trxMarketRate(ctx context.Context, now time.Time) (trxMarketRateSnapshot, error) {
	if s == nil {
		return trxMarketRateSnapshot{}, errors.New("TRX market rate service unavailable")
	}
	s.trxRateMu.Lock()
	defer s.trxRateMu.Unlock()
	if s.RuntimeCfg != nil {
		if cfg := s.RuntimeCfg.Load(); cfg != nil && cfg.TronTRXRateValidUntilNs > now.UnixNano() && cfg.TronTRXRateObservedAtNs > 0 && now.Sub(time.Unix(0, cfg.TronTRXRateObservedAtNs)) <= trxMarketRateMaxAge {
			return trxMarketRateSnapshot{Rate: cfg.TronTRXRate, ObservedAt: time.Unix(0, cfg.TronTRXRateObservedAtNs).UTC(), ValidUntil: time.Unix(0, cfg.TronTRXRateValidUntilNs).UTC()}, nil
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	quote, err := s.fetchTRXRate(ctx)
	if err != nil {
		return trxMarketRateSnapshot{}, err
	}
	rate, err := trxRateFromQuote(quote)
	if err != nil {
		return trxMarketRateSnapshot{}, err
	}
	snapshot := trxMarketRateSnapshot{Rate: rate, ObservedAt: now.UTC(), ValidUntil: now.Add(trxMarketRateFreshFor).UTC()}
	s.cacheTRXMarketRate(snapshot)
	return snapshot, nil
}

func (s *ControlPlaneService) cacheTRXMarketRate(snapshot trxMarketRateSnapshot) {
	if s == nil || s.RuntimeCfg == nil {
		return
	}
	s.configMu.Lock()
	defer s.configMu.Unlock()
	current := s.RuntimeCfg.Load()
	if current == nil {
		return
	}
	next := copyRuntimeConfig(current)
	next.TronTRXRate, next.TronTRXRateObservedAtNs, next.TronTRXRateValidUntilNs = snapshot.Rate, snapshot.ObservedAt.UnixNano(), snapshot.ValidUntil.UnixNano()
	s.RuntimeCfg.Store(next)
}

func (s *ControlPlaneService) trxDepositRate(ctx context.Context, c *config.RuntimeConfig, now time.Time) (trxMarketRateSnapshot, error) {
	if c.TronTRXRateSource == "fixed" {
		return trxMarketRateSnapshot{Rate: c.TronTRXRatio, ObservedAt: now.UTC(), ValidUntil: now.Add(24 * time.Hour).UTC()}, nil
	}
	return s.trxMarketRate(ctx, now)
}

func fetchTRXUSDTQuote(ctx context.Context, client *http.Client) (trxMarketQuote, error) {
	if client == nil {
		client = &http.Client{Timeout: 4 * time.Second}
	}
	u, _ := url.Parse(trxMarketRateURL)
	q := u.Query()
	q.Set("symbol", "TRXUSDT")
	u.RawQuery = q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return trxMarketQuote{}, err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return trxMarketQuote{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return trxMarketQuote{}, fmt.Errorf("TRX market quote status %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, trxMarketRateMaxBody+1))
	if err != nil {
		return trxMarketQuote{}, err
	}
	if len(raw) > trxMarketRateMaxBody {
		return trxMarketQuote{}, errors.New("TRX market quote exceeds size limit")
	}
	var quote trxMarketQuote
	if err := json.Unmarshal(raw, &quote); err != nil {
		return trxMarketQuote{}, err
	}
	if _, err := trxRateFromQuote(quote); err != nil {
		return trxMarketQuote{}, err
	}
	return quote, nil
}

func trxRateFromQuote(quote trxMarketQuote) (float64, error) {
	if quote.Symbol != "TRXUSDT" || strings.TrimSpace(quote.Price) == "" {
		return 0, errors.New("invalid TRXUSDT market quote")
	}
	price, err := strconv.ParseFloat(quote.Price, 64)
	if err != nil || math.IsNaN(price) || math.IsInf(price, 0) || price <= 0 || price > 1_000_000 {
		return 0, errors.New("invalid TRXUSDT market quote")
	}
	return price, nil
}
