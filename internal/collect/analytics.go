package collect

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/vinistoisr/zerotrust-exporter/v2/internal/metrics"
)

const (
	rowLimit = 10000
	// Longer windows are sampled more heavily, which can hide small counts.
	maxWindow  = time.Hour
	maxCatchUp = 6 * time.Hour
)

// row is one group from an analytics dataset. Each query uses a few of the fields.
type row struct {
	Count float64 `json:"count"`
	Sum   struct {
		Bits          float64 `json:"bits"`
		Packets       float64 `json:"packets"`
		Bytes         float64 `json:"bytes"`
		BytesSent     float64 `json:"httpHostBytesSent"`
		BytesReceived float64 `json:"httpHostBytesRcvd"`
	} `json:"sum"`
	Avg struct {
		TunnelState  *float64 `json:"tunnelState"`
		ResolverTime float64  `json:"customResolverTimeInMs"`
	} `json:"avg"`
	Uniq struct {
		DeviceIDs    float64 `json:"deviceIds"`
		Applications float64 `json:"applications"`
		Users        float64 `json:"users"`
	} `json:"uniq"`
	Quantiles  map[string]*float64 `json:"quantiles"` // null when nothing was measured
	Dimensions struct {
		ResolverDecision  int    `json:"resolverDecision"`
		PolicyName        string `json:"policyName"`
		Action            string `json:"action"`
		Transport         int    `json:"transport"`
		IsSuccessfulLogin int    `json:"isSuccessfulLogin"`
		IdentityProvider  string `json:"identityProvider"`
		AppID             string `json:"appId"`
		TunnelName        string `json:"tunnelName"`
		Direction         string `json:"direction"`
		EdgeColoName      string `json:"edgeColoName"`

		Country           string  `json:"country"`
		LocationName      string  `json:"locationName"`
		CategoryID        int     `json:"categoryId"`
		ResolverAddress   string  `json:"customResolverAddress"`
		Type              string  `json:"type"`
		Decision          string  `json:"decision"`
		ApplicationStatus string  `json:"applicationStatus"`
		OnRamp            string  `json:"onRamp"`
		Protocol          string  `json:"protocol"`
		TestID            string  `json:"testId"`
		Event             string  `json:"event"`
		Level             string  `json:"level"`
		Product           string  `json:"resourceProduct"`
		ActionType        string  `json:"actionType"`
		ActionResult      string  `json:"actionResult"`
		JobID             int64   `json:"jobId"`
		Final             int     `json:"final"`
		Success           int     `json:"success"`
		DestinationType   string  `json:"destinationType"`
		Datetime          string  `json:"datetime"`
		DeviceID          string  `json:"deviceId"`
		Status            any     `json:"status"` // text for devices, a number for Logpush
		Latency           float64 `json:"handshakeLatencyMs"`
		Loss              float64 `json:"estimatedLossPct"`
		ConnectionType    string  `json:"connectionType"`
		TunnelType        string  `json:"tunnelType"`
		ISP               string  `json:"ispIPv4Aso"`
		ISPCountry        string  `json:"ispIPv4Country"`
		Firewall          string  `json:"firewallEnabled"`
		AlwaysOn          string  `json:"alwaysOn"`
		SwitchLocked      string  `json:"switchLocked"`
	} `json:"dimensions"`
}

// timeField is the dimension each dataset filters time by.
func timeField(dataset string) string {
	if dataset == "auditLogsGroups" {
		return "datetimeMinute"
	}
	return "datetime"
}

// groups queries one dataset for one time window.
func (s *set) groups(ctx context.Context, dataset, fields string, from, to time.Time) ([]row, error) {
	order := ""
	if dataset == "warpDeviceAdaptiveGroups" {
		order = "orderBy: [datetime_DESC], " // if a huge fleet is cut off, keep the newest
	}
	q := fmt.Sprintf(`query ZeroTrustExporter($accountTag: string!, $from: Time!, $to: Time!) {
  viewer {
    accounts(filter: { accountTag: $accountTag }) {
      rows: %s(limit: %d, %sfilter: { %s_geq: $from, %[4]s_lt: $to }) {
        %s
      }
    }
  }
}`, dataset, rowLimit, order, timeField(dataset), fields)
	var out struct {
		Rows []row `json:"rows"`
	}
	err := s.c.GraphQL(ctx, q, map[string]any{
		"accountTag": s.c.AccountID,
		"from":       from.UTC().Format(time.RFC3339),
		"to":         to.UTC().Format(time.RFC3339),
	}, &out)
	if err == nil && len(out.Rows) >= rowLimit {
		slog.Warn("analytics result was cut off, so counts are too low", "dataset", dataset, "limit", rowLimit)
	}
	return out.Rows, err
}

// accumulate turns a dataset into counters. Each run reads the time since the
// previous run, so every event is counted once however often Prometheus scrapes.
func (s *set) accumulate(dataset, fields string, add func(*metrics.Batch, row)) func(context.Context) (*metrics.Batch, error) {
	var (
		mu     sync.Mutex
		totals = metrics.NewBatch()
		known  = map[string]bool{}
		next   time.Time
	)
	return func(ctx context.Context) (*metrics.Batch, error) {
		mu.Lock()
		defer mu.Unlock()
		end := s.opt.Now().Add(-s.opt.AnalyticsDelay).Truncate(time.Minute)
		if next.IsZero() {
			next = end.Add(-max(s.opt.Interval, time.Minute)).Truncate(time.Minute)
		}
		if oldest := end.Add(-maxCatchUp); next.Before(oldest) {
			slog.Warn("skipping analytics that are too old to catch up on", "dataset", dataset, "from", next, "to", oldest)
			next = oldest
		}
		for next.Before(end) {
			to := next.Add(maxWindow)
			if to.After(end) {
				to = end
			}
			rows, err := s.groups(ctx, dataset, fields, next, to)
			if err != nil {
				return nil, err // next is unchanged, so this window is retried
			}
			for _, r := range rows {
				add(totals, r)
			}
			next = to
		}
		// A series that starts at 3 looks to Prometheus like nothing happened,
		// so each new one is shown at zero first and at its value next time.
		return totals.CloneFromZero(known), nil
	}
}

type collectFunc = func(context.Context) (*metrics.Batch, error)

// dnsDecisions maps resolverDecision codes to a readable name and outcome.
var dnsDecisions = map[int][2]string{
	0:  {"unknown", "unknown"},
	1:  {"allowed", "allowed_by_query_name"},
	2:  {"blocked", "blocked_by_query_name"},
	3:  {"blocked", "blocked_by_category"},
	4:  {"allowed", "allowed_no_location"},
	5:  {"allowed", "allowed_no_policy_match"},
	6:  {"blocked", "blocked_always_category"},
	7:  {"overridden", "override_safe_search"},
	8:  {"overridden", "override_applied"},
	9:  {"blocked", "blocked_by_policy"},
	10: {"allowed", "allowed_by_policy"},
}

func (s *set) gatewayDNS() collectFunc {
	return s.accumulate("gatewayResolverQueriesAdaptiveGroups", "count dimensions { resolverDecision policyName locationName }",
		func(b *metrics.Batch, r row) {
			d := dnsDecision(r)
			b.Add(metrics.GatewayDNS, r.Count, d[0], d[1], r.Dimensions.PolicyName)
			b.Add(metrics.GatewayDNSLocation, r.Count, r.Dimensions.LocationName, d[0])
		})
}

func dnsDecision(r row) [2]string {
	if d, ok := dnsDecisions[r.Dimensions.ResolverDecision]; ok {
		return d
	}
	return [2]string{"unknown", fmt.Sprintf("code_%d", r.Dimensions.ResolverDecision)}
}

func (s *set) gatewayHTTP() collectFunc {
	return s.accumulate("gatewayL7RequestsAdaptiveGroups", "count dimensions { action }",
		func(b *metrics.Batch, r row) { b.Add(metrics.GatewayHTTP, r.Count, r.Dimensions.Action) })
}

// transports maps the transport codes documented in the analytics schema.
var transports = map[int]string{0: "tcp", 1: "quic", 2: "udp"}

func (s *set) gatewayNetwork() collectFunc {
	return s.accumulate("gatewayL4SessionsAdaptiveGroups", "count dimensions { action transport }",
		func(b *metrics.Batch, r row) {
			name, ok := transports[r.Dimensions.Transport]
			if !ok {
				name = fmt.Sprintf("code_%d", r.Dimensions.Transport)
			}
			b.Add(metrics.GatewayNetwork, r.Count, r.Dimensions.Action, name)
		})
}

func (s *set) accessLogins() collectFunc {
	return s.accumulate("accessLoginRequestsAdaptiveGroups", "count dimensions { isSuccessfulLogin identityProvider appId country }",
		func(b *metrics.Batch, r row) {
			result := "failure"
			if r.Dimensions.IsSuccessfulLogin == 1 {
				result = "success"
			}
			b.Add(metrics.AccessLogins, r.Count, result, r.Dimensions.IdentityProvider, r.Dimensions.AppID)
			b.Add(metrics.AccessCountry, r.Count, r.Dimensions.Country, result)
		})
}

func (s *set) magicTraffic() collectFunc {
	return s.accumulate("magicTransitTunnelTrafficAdaptiveGroups", "sum { bits packets } dimensions { tunnelName direction }",
		func(b *metrics.Batch, r row) {
			if r.Dimensions.TunnelName == "" {
				return // traffic that did not use a tunnel
			}
			b.Add(metrics.MagicBytes, r.Sum.Bits/8, r.Dimensions.TunnelName, r.Dimensions.Direction)
			b.Add(metrics.MagicPackets, r.Sum.Packets, r.Dimensions.TunnelName, r.Dimensions.Direction)
		})
}

func (s *set) magicHealth(ctx context.Context) (*metrics.Batch, error) {
	end := s.opt.Now().Add(-s.opt.AnalyticsDelay).Truncate(time.Minute)
	rows, err := s.groups(ctx, "magicTransitTunnelHealthChecksAdaptiveGroups",
		"avg { tunnelState } dimensions { tunnelName edgeColoName }", end.Add(-5*time.Minute), end)
	if err != nil {
		return nil, err
	}
	b := metrics.NewBatch()
	sum, n := map[string]float64{}, map[string]float64{}
	for _, r := range rows {
		name := r.Dimensions.TunnelName
		if name == "" || r.Avg.TunnelState == nil {
			continue
		}
		v := *r.Avg.TunnelState
		sum[name] += v
		n[name]++
		for _, st := range []string{"healthy", "degraded", "down"} {
			b.Add(metrics.MagicColos, metrics.Bool(st == tunnelState(v)), name, st)
		}
	}
	for name := range sum {
		b.Set(metrics.MagicHealth, sum[name]/n[name], name)
	}
	return b, nil
}

// tunnelState names an averaged state. Cloudflare reports 1 healthy, 0.5
// degraded, 0 down; an average in between means the state changed.
func tunnelState(v float64) string {
	switch {
	case v >= 1:
		return "healthy"
	case v <= 0:
		return "down"
	}
	return "degraded"
}

func (s *set) magicConnectors(ctx context.Context) (*metrics.Batch, error) {
	var list []struct {
		ID            string `json:"id"`
		Version       string `json:"last_seen_version"`
		LastHeartbeat string `json:"last_heartbeat"`
		Device        struct {
			Serial string `json:"serial_number"`
		} `json:"device"`
	}
	if _, err := s.c.Get(ctx, s.c.Account("magic/connectors"), nil, &list); err != nil {
		return nil, err
	}
	b := metrics.NewBatch()
	for _, c := range list {
		// The API documents this only as a string, so accept what parses.
		if t, err := time.Parse(time.RFC3339, c.LastHeartbeat); err == nil {
			setTime(b, metrics.MagicHeartbeat, t, c.ID, c.Device.Serial, c.Version)
		}
	}
	return b, nil
}
