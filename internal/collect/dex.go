package collect

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"sync"
	"time"

	"github.com/vinistoisr/zerotrust-exporter/v2/internal/cloudflare"
	"github.com/vinistoisr/zerotrust-exporter/v2/internal/metrics"
)

type dexTiming struct {
	History []struct {
		AvgMs      *float64 `json:"avgMs"`
		TimePeriod struct {
			Value int    `json:"value"`
			Units string `json:"units"`
		} `json:"timePeriod"`
	} `json:"history"`
}

type dexTest struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Kind        string `json:"kind"`
	Description string `json:"description"`
	Host        string `json:"host"`
	Enabled     bool   `json:"enabled"`
	Traceroute  *struct {
		RoundTripTime dexTiming `json:"roundTripTime"`
	} `json:"tracerouteResults"`
	HTTP *struct {
		ResourceFetchTime dexTiming `json:"resourceFetchTime"`
	} `json:"httpResults"`
}

// dexStat is a time series; the newest slot with data is the current value.
type dexStat struct {
	Slots []struct {
		Timestamp string   `json:"timestamp"`
		Value     *float64 `json:"value"`
	} `json:"slots"`
}

func (d dexStat) latest() (v float64, ok bool) {
	newest := ""
	for _, s := range d.Slots {
		if s.Value != nil && (!ok || s.Timestamp > newest) {
			newest, v, ok = s.Timestamp, *s.Value, true
		}
	}
	return v, ok
}

func (s *set) dexOverview(ctx context.Context) ([]dexTest, error) {
	var tests []dexTest
	for page := 1; ; page++ {
		var r struct {
			Tests []dexTest `json:"tests"`
		}
		_, err := s.c.Get(ctx, s.c.Account("dex/tests/overview"), query("page", fmt.Sprint(page), "per_page", "50"), &r)
		if err != nil {
			return nil, err
		}
		tests = append(tests, r.Tests...)
		if len(r.Tests) < 50 {
			return tests, nil
		}
	}
}

func (s *set) dexTests(ctx context.Context) (*metrics.Batch, error) {
	tests, err := s.dexOverview(ctx)
	if err != nil {
		return nil, err
	}
	b := metrics.NewBatch()
	var (
		mu   sync.Mutex
		wg   sync.WaitGroup
		errs []error
		read int
	)
	for _, t := range tests {
		timing := dexTiming{}
		switch {
		case t.Kind == "traceroute" && t.Traceroute != nil:
			timing = t.Traceroute.RoundTripTime
		case t.Kind == "http" && t.HTTP != nil:
			timing = t.HTTP.ResourceFetchTime
		}
		for _, h := range timing.History {
			if h.TimePeriod.Value == 1 && h.TimePeriod.Units == "hours" && h.AvgMs != nil {
				mu.Lock()
				b.Set(metrics.DexAvg, *h.AvgMs, t.ID, t.Name, t.Description, t.Host, t.Kind)
				mu.Unlock()
			}
		}
		if !t.Enabled || (t.Kind != "traceroute" && t.Kind != "http") {
			continue
		}
		wg.Go(func() {
			values, err := s.dexDetail(ctx, t)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				errs = append(errs, fmt.Errorf("test %q: %w", t.Name, err))
				return
			}
			read++
			for def, stat := range values {
				if v, ok := stat.latest(); ok {
					b.Set(def, v, t.ID, t.Name, t.Host)
				}
			}
		})
	}
	wg.Wait()
	if len(errs) > 0 {
		if read == 0 {
			return nil, errors.Join(errs...)
		}
		// One broken test should not hide the others.
		slog.Warn("some DEX tests could not be read", "error", errors.Join(errs...))
	}
	return b, nil
}

// dexQuantiles reports how each test performs across the whole fleet.
func (s *set) dexQuantiles(ctx context.Context) (*metrics.Batch, error) {
	tests, err := s.dexOverview(ctx)
	if err != nil {
		return nil, err
	}
	b := metrics.NewBatch()
	if len(tests) == 0 {
		return b, nil
	}
	names := map[string]string{}
	for _, t := range tests {
		names[t.ID] = t.Name
	}
	for _, d := range []struct {
		dataset, field string
		def            *metrics.Def
	}{
		{"dexHttpTestResultsAdaptiveGroups", "resourceFetchTimeMs", metrics.DexFetchQ},
		{"dexTracerouteTestResultsAdaptiveGroups", "roundTripTimeMs", metrics.TraceRTTQ},
	} {
		rows, err := s.recent(ctx, d.dataset, "uniq { deviceIds } quantiles { "+quantileFields(d.field)+" } dimensions { testId }")
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			id := r.Dimensions.TestID
			if names[id] == "" {
				continue // deleted since
			}
			setQuantiles(b, d.def, r, d.field, id, names[id])
			b.Set(metrics.DexDevices, r.Uniq.DeviceIDs, id, names[id])
		}
	}
	return b, nil
}

// dexGet requests a test's results. Cloudflare's published schema names the time
// parameters from and to, but the API requires timeStart and timeEnd and rejects
// a mix (checked December 2026). The schema's names are the fallback.
func (s *set) dexGet(ctx context.Context, path string, out any) error {
	now := s.opt.Now().UTC()
	from, to := now.Add(-time.Hour).Format(time.RFC3339), now.Format(time.RFC3339)
	_, err := s.c.Get(ctx, s.c.Account(path), query("timeStart", from, "timeEnd", to, "interval", "minute"), out)
	if cloudflare.IsBadRequest(err) {
		if _, err2 := s.c.Get(ctx, s.c.Account(path), query("from", from, "to", to, "interval", "minute"), out); err2 == nil {
			return nil
		}
	}
	return err
}

func (s *set) dexDetail(ctx context.Context, t dexTest) (map[*metrics.Def]dexStat, error) {
	if t.Kind == "traceroute" {
		var r struct {
			Stats struct {
				RTT   dexStat `json:"roundTripTimeMs"`
				Hops  dexStat `json:"hopsCount"`
				Loss  dexStat `json:"packetLossPct"`
				Avail dexStat `json:"availabilityPct"`
			} `json:"tracerouteStats"`
		}
		err := s.dexGet(ctx, "dex/traceroute-tests/"+url.PathEscape(t.ID), &r)
		return map[*metrics.Def]dexStat{
			metrics.TraceRTT: r.Stats.RTT, metrics.TraceHops: r.Stats.Hops,
			metrics.TraceLoss: r.Stats.Loss, metrics.TraceAvail: r.Stats.Avail,
		}, err
	}

	var r struct {
		Stats struct {
			Avail  dexStat `json:"availabilityPct"`
			Fetch  dexStat `json:"resourceFetchTimeMs"`
			Server dexStat `json:"serverResponseTimeMs"`
			DNS    dexStat `json:"dnsResponseTimeMs"`
		} `json:"httpStats"`
	}
	err := s.dexGet(ctx, "dex/http-tests/"+url.PathEscape(t.ID), &r)
	return map[*metrics.Def]dexStat{
		metrics.DexAvailability: r.Stats.Avail, metrics.DexFetch: r.Stats.Fetch,
		metrics.DexServer: r.Stats.Server, metrics.DexDNS: r.Stats.DNS,
	}, err
}
