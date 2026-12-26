package collect

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/vinistoisr/zerotrust-exporter/v2/internal/metrics"
)

// recentWindow is the period that "recent" gauges describe. It is long enough to
// hold several samples from each device.
const recentWindow = 15 * time.Minute

// recent queries the latest complete recentWindow of a dataset.
func (s *set) recent(ctx context.Context, dataset, fields string) ([]row, error) {
	end := s.opt.Now().Add(-s.opt.AnalyticsDelay).Truncate(time.Minute)
	return s.groups(ctx, dataset, fields, end.Add(-recentWindow), end)
}

var quantiles = []struct {
	suffix, label string
	q             float64
}{{"P50", "0.5", 0.5}, {"P95", "0.95", 0.95}, {"P99", "0.99", 0.99}}

func quantileFields(field string) string {
	var out []string
	for _, q := range quantiles {
		out = append(out, field+q.suffix)
	}
	return strings.Join(out, " ")
}

// setQuantiles exports the quantiles Cloudflare calculated for a row.
func setQuantiles(b *metrics.Batch, def *metrics.Def, r row, field string, labels ...string) {
	for _, q := range quantiles {
		if v := r.Quantiles[field+q.suffix]; v != nil {
			b.Set(def, *v, append(labels[:len(labels):len(labels)], q.label)...)
		}
	}
}

func orUnknown(s string) string {
	if s = strings.ToLower(strings.TrimSpace(s)); s != "" {
		return s
	}
	return "unknown"
}

// dnsCategories counts DNS queries by content category.
func (s *set) dnsCategories() collectFunc {
	names := map[int]string{}
	var loaded time.Time
	run := s.accumulate("gatewayResolverByCategoryAdaptiveGroups", "count dimensions { categoryId resolverDecision }",
		func(b *metrics.Batch, r row) {
			name := names[r.Dimensions.CategoryID]
			if name == "" {
				name = "category " + strconv.Itoa(r.Dimensions.CategoryID)
			}
			b.Add(metrics.GatewayDNSCategory, r.Count, name, dnsDecision(r)[0])
		})
	return func(ctx context.Context) (*metrics.Batch, error) {
		if time.Since(loaded) > 24*time.Hour {
			type category struct {
				ID   int    `json:"id"`
				Name string `json:"name"`
				Subs []struct {
					ID   int    `json:"id"`
					Name string `json:"name"`
				} `json:"subcategories"`
			}
			var list []category
			// Without names the series would be renamed later, so this must work first.
			if _, err := s.c.Get(ctx, s.c.Account("gateway/categories"), nil, &list); err != nil {
				return nil, err
			}
			for _, c := range list {
				names[c.ID] = c.Name
				for _, sub := range c.Subs {
					names[sub.ID] = sub.Name
				}
			}
			loaded = time.Now()
		}
		return run(ctx)
	}
}

func (s *set) dnsLatency(ctx context.Context) (*metrics.Batch, error) {
	b := metrics.NewBatch()
	const field = "executionTimeMs"
	rows, err := s.recent(ctx, "gatewayResolverByRuleExecutionPerformanceAdaptiveGroups", "count quantiles { "+quantileFields(field)+" }")
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		if r.Count > 0 {
			setQuantiles(b, metrics.GatewayDNSLatency, r, field)
		}
	}
	rows, err = s.recent(ctx, "gatewayResolverByCustomResolverGroups", "count avg { customResolverTimeInMs } dimensions { customResolverAddress }")
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		if r.Dimensions.ResolverAddress != "" {
			b.Set(metrics.GatewayResolver, r.Avg.ResolverTime, r.Dimensions.ResolverAddress)
		}
	}
	return b, nil
}

func (s *set) isolation() collectFunc {
	sessions := s.accumulate("browserIsolationSessionsAdaptiveGroups", "count",
		func(b *metrics.Batch, r row) { b.Add(metrics.IsolationSessions, r.Count) })
	actions := s.accumulate("browserIsolationUserActionsAdaptiveGroups", "count dimensions { type decision }",
		func(b *metrics.Batch, r row) {
			b.Add(metrics.IsolationActions, r.Count, orUnknown(r.Dimensions.Type), orUnknown(r.Dimensions.Decision))
		})
	return func(ctx context.Context) (*metrics.Batch, error) {
		a, err := sessions(ctx)
		if err != nil {
			return nil, err
		}
		b, err := actions(ctx)
		if err != nil {
			return nil, err
		}
		a.Merge(b)
		return a, nil
	}
}

// shadowIT describes the last 24 hours. The data is hourly, so it cannot be
// turned into counters like the other datasets.
func (s *set) shadowIT(ctx context.Context) (*metrics.Batch, error) {
	end := s.opt.Now().UTC().Truncate(time.Hour)
	rows, err := s.groups(ctx, "shadowIt1hGroups",
		"sum { httpHostBytesSent httpHostBytesRcvd } uniq { applications users } dimensions { applicationStatus }", end.Add(-24*time.Hour), end)
	if err != nil {
		return nil, err
	}
	b := metrics.NewBatch()
	for _, r := range rows {
		status := orUnknown(r.Dimensions.ApplicationStatus)
		b.Add(metrics.ShadowApps, r.Uniq.Applications, status)
		b.Add(metrics.ShadowUsers, r.Uniq.Users, status)
		b.Add(metrics.ShadowBytes, r.Sum.BytesSent, status, "sent")
		b.Add(metrics.ShadowBytes, r.Sum.BytesReceived, status, "received")
	}
	return b, nil
}

func (s *set) privateNetwork() collectFunc {
	return s.accumulate("cloudflareTunnelsAnalyticsAdaptiveGroups", "sum { bits } dimensions { onRamp protocol }",
		func(b *metrics.Batch, r row) {
			b.Add(metrics.PrivateNetwork, r.Sum.Bits/8, orUnknown(r.Dimensions.OnRamp), orUnknown(r.Dimensions.Protocol))
		})
}

func (s *set) clientEvents() collectFunc {
	return s.accumulate("warpClientLogEventsGroups", "count dimensions { event level }",
		func(b *metrics.Batch, r row) {
			b.Add(metrics.ClientEvents, r.Count, orUnknown(r.Dimensions.Event), orUnknown(r.Dimensions.Level))
		})
}

func (s *set) auditLog() collectFunc {
	return s.accumulate("auditLogsGroups", "count dimensions { resourceProduct actionType actionResult }",
		func(b *metrics.Batch, r row) {
			b.Add(metrics.AuditEvents, r.Count, orUnknown(r.Dimensions.Product), orUnknown(r.Dimensions.ActionType), orUnknown(r.Dimensions.ActionResult))
		})
}

func (s *set) logpush() collectFunc {
	return s.accumulate("logpushHealthAdaptiveGroups", "count sum { bytes } dimensions { jobId destinationType final success }",
		func(b *metrics.Batch, r row) {
			job, dest := strconv.FormatInt(r.Dimensions.JobID, 10), orUnknown(r.Dimensions.DestinationType)
			result := "retried"
			switch {
			case r.Dimensions.Success == 1:
				result = "delivered"
				b.Add(metrics.LogpushBytes, r.Sum.Bytes, job, dest)
			case r.Dimensions.Final == 1:
				result = "lost"
			}
			b.Add(metrics.LogpushUploads, r.Count, job, dest, result)
		})
}

// devicesConnection summarizes the newest report from each connected device.
func (s *set) devicesConnection(ctx context.Context) (*metrics.Batch, error) {
	rows, err := s.recent(ctx, "warpDeviceAdaptiveGroups", `dimensions {
          datetime deviceId status handshakeLatencyMs estimatedLossPct connectionType tunnelType
          ispIPv4Aso ispIPv4Country firewallEnabled alwaysOn switchLocked
        }`)
	if err != nil {
		return nil, err
	}
	latest := map[string]row{}
	for _, r := range rows {
		if old, ok := latest[r.Dimensions.DeviceID]; !ok || r.Dimensions.Datetime > old.Dimensions.Datetime {
			latest[r.Dimensions.DeviceID] = r
		}
	}
	b := metrics.NewBatch()
	var latency, loss []float64
	for _, r := range latest {
		d := r.Dimensions
		if st, _ := d.Status.(string); st != "" && !strings.EqualFold(st, "connected") {
			continue
		}
		if d.Latency > 0 { // zero means not measured
			latency = append(latency, d.Latency)
			loss = append(loss, d.Loss)
		}
		b.Add(metrics.DevicesByConnection, 1, orUnknown(d.ConnectionType))
		b.Add(metrics.DevicesByProtocol, 1, orUnknown(d.TunnelType))
		b.Add(metrics.DevicesBySetting, 1, "firewall", orUnknown(d.Firewall))
		b.Add(metrics.DevicesBySetting, 1, "always_on", orUnknown(d.AlwaysOn))
		b.Add(metrics.DevicesBySetting, 1, "switch_locked", orUnknown(d.SwitchLocked))
		if s.opt.PersonalData && d.ISP != "" { // a provider can point to one person
			country := d.ISPCountry
			if country == "REDACTED" { // Cloudflare hides it from some tokens
				country = ""
			}
			b.Add(metrics.DevicesByISP, 1, d.ISP, country)
		}
	}
	sort.Float64s(latency)
	sort.Float64s(loss)
	for _, q := range quantiles {
		if n := len(latency); n > 0 {
			i := max(int(math.Ceil(q.q*float64(n)))-1, 0)
			b.Set(metrics.DevicesLatency, latency[i], q.label)
			b.Set(metrics.DevicesLoss, loss[i], q.label)
		}
	}
	return b, nil
}

const (
	postureKeep     = 24 * time.Hour
	posturePageSize = 100
	postureMaxPages = 10 // for one period; a fuller period is split
)

type postureResult struct {
	rule, kind string
	success    bool
	at         time.Time
}

// devicePosture tracks the latest result of each posture check on each device.
// Cloudflare only offers a log of results, so each run reads what is new.
func (s *set) devicePosture() collectFunc {
	var (
		latest = map[[2]string]postureResult{}
		since  time.Time
	)
	return func(ctx context.Context) (*metrics.Batch, error) {
		now := s.opt.Now().UTC()
		if from := now.Add(-postureKeep); since.Before(from) {
			since = from
		}
		read := func(from, to time.Time, page int) (int, error) {
			var list []struct {
				Timestamp time.Time `json:"timestamp"`
				Device    struct {
					ID string `json:"id"`
				} `json:"device"`
				Posture struct {
					ID      string `json:"id"`
					Name    string `json:"name"`
					Type    string `json:"type"`
					Success bool   `json:"success"`
				} `json:"posture"`
			}
			// This endpoint does not report a total, so a short page is the end.
			_, err := s.c.Get(ctx, s.c.Account("devices/logs/posture"), query(
				"since", from.Format(time.RFC3339), "until", to.Format(time.RFC3339),
				"page", strconv.Itoa(page), "per_page", strconv.Itoa(posturePageSize)), &list)
			for _, r := range list {
				k := [2]string{r.Device.ID, r.Posture.ID}
				if r.Timestamp.After(latest[k].at) {
					latest[k] = postureResult{r.Posture.Name, r.Posture.Type, r.Posture.Success, r.Timestamp}
				}
			}
			return len(list), err
		}
		// since only moves past a period once all of it has been read.
		for period := now.Sub(since); since.Before(now); {
			to := since.Add(period)
			if to.After(now) {
				to = now
			}
			full := true
			for page := 1; full && page <= postureMaxPages; page++ {
				n, err := read(since, to, page)
				if err != nil {
					return nil, err
				}
				full = n >= posturePageSize
			}
			if !full {
				since = to
				continue
			}
			if period = (to.Sub(since) / 2).Truncate(time.Second); period < time.Second {
				return nil, fmt.Errorf("more than %d posture results in one second", postureMaxPages*posturePageSize)
			}
		}
		since = now.Add(-5 * time.Minute) // overlap, in case results arrive late

		b := metrics.NewBatch()
		for k, r := range latest {
			if now.Sub(r.at) > postureKeep {
				delete(latest, k)
				continue
			}
			// Both results, so a check that starts failing goes from zero to one.
			b.Add(metrics.PostureDevices, metrics.Bool(r.success), r.rule, r.kind, "pass")
			b.Add(metrics.PostureDevices, metrics.Bool(!r.success), r.rule, r.kind, "fail")
		}
		return b, nil
	}
}
