package collect

import (
	"context"
	"strconv"
	"strings"

	"github.com/vinistoisr/zerotrust-exporter/v2/internal/cloudflare"
	"github.com/vinistoisr/zerotrust-exporter/v2/internal/metrics"
)

func (s *set) casbIntegrations(ctx context.Context) (*metrics.Batch, error) {
	type integration struct {
		Status      string `json:"status"`
		Paused      bool   `json:"is_paused"`
		Application struct {
			Name string `json:"display_name"`
		} `json:"application"`
	}
	const size = 50
	b := metrics.NewBatch()
	// This endpoint calls its page size page_size, unlike the others.
	for page := 1; ; page++ {
		var list []integration
		info, err := s.c.Get(ctx, s.c.Account("one/integrations"),
			query("page", strconv.Itoa(page), "page_size", strconv.Itoa(size)), &list)
		if err != nil {
			return nil, err
		}
		for _, i := range list {
			status := strings.ToLower(i.Status)
			if i.Paused {
				status = "paused"
			}
			b.Add(metrics.CASBIntegrations, 1, i.Application.Name, status)
		}
		if len(list) == 0 || info == nil || page*size >= info.TotalCount {
			return b, nil
		}
	}
}

func (s *set) casbFindings(ctx context.Context) (*metrics.Batch, error) {
	list, err := cloudflare.ListPages[struct {
		Active  float64 `json:"active_count"`
		Ignored bool    `json:"ignored"`
		Finding struct {
			Severity string `json:"severity"`
			Vendor   string `json:"vendor"`
		} `json:"finding"`
		Override *struct {
			Severity string `json:"severity"`
		} `json:"severity_override"`
	}](ctx, s.c, s.c.Account("data-security/posture/findings"), query("ignored", "false"), 50)
	if err != nil {
		return nil, err
	}
	b := metrics.NewBatch()
	for _, f := range list {
		if f.Ignored {
			continue
		}
		sev := f.Finding.Severity
		if f.Override != nil && f.Override.Severity != "" {
			sev = f.Override.Severity
		}
		b.Add(metrics.CASBFindings, f.Active, f.Finding.Vendor, strings.ToLower(sev))
	}
	return b, nil
}
