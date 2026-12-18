package api

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"

	"prism/internal/service"
)

const maxNodeLatencyMs = 3_600_000

var nodeLatencyNumber = regexp.MustCompile(`(?i)^(?:\d+(?:\.\d*)?|\.\d+)(?:e[+-]?\d+)?$`)

func parseNodeLatencyBound(raw, field string) (*float64, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	value, err := strconv.ParseFloat(raw, 64)
	if !nodeLatencyNumber.MatchString(raw) || err != nil || !validNodeLatencyBound(value) {
		return nil, fmt.Errorf("%s: must be finite and between 0 and %d milliseconds", field, maxNodeLatencyMs)
	}
	return &value, nil
}

func validNodeLatencyBound(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0) && value >= 0 && value <= maxNodeLatencyMs
}

// List and export use the same bounds: minimum inclusive, maximum exclusive.
func validateNodeOperationalFilters(filters *service.NodeFilters) error {
	if filters.HasEgressIP != nil && !*filters.HasEgressIP && filters.EgressIP != nil && strings.TrimSpace(*filters.EgressIP) != "" {
		return fmt.Errorf("has_egress_ip: no egress IP conflicts with an exact egress address")
	}
	for _, bound := range []struct {
		name  string
		value *float64
	}{{"latency_min", filters.LatencyMin}, {"latency_max", filters.LatencyMax}} {
		if bound.value != nil && !validNodeLatencyBound(*bound.value) {
			return fmt.Errorf("%s: must be finite and between 0 and %d milliseconds", bound.name, maxNodeLatencyMs)
		}
	}
	if filters.LatencyMin != nil && filters.LatencyMax != nil && *filters.LatencyMin >= *filters.LatencyMax {
		return fmt.Errorf("latency_min: must be less than latency_max")
	}
	if filters.Region != nil {
		region := strings.ToLower(strings.TrimSpace(*filters.Region))
		if len(region) != 2 || region[0] < 'a' || region[0] > 'z' || region[1] < 'a' || region[1] > 'z' {
			return fmt.Errorf("region: must be a two-letter country/region code")
		}
		filters.Region = &region
	}
	return nil
}
