package collect

import (
	"context"
	"encoding/json"
	"time"

	"github.com/vinistoisr/zerotrust-exporter/v2/internal/cloudflare"
	"github.com/vinistoisr/zerotrust-exporter/v2/internal/metrics"
)

func (s *set) accessApps(ctx context.Context) (*metrics.Batch, error) {
	list, err := cloudflare.ListPages[struct {
		ID       string `json:"id"`
		Name     string `json:"name"`
		Type     string `json:"type"`
		Policies []struct {
			Decision string                       `json:"decision"`
			Include  []map[string]json.RawMessage `json:"include"`
		} `json:"policies"`
	}](ctx, s.c, s.c.Account("access/apps"), nil, 100)
	if err != nil {
		return nil, err
	}
	b := metrics.NewBatch()
	for _, a := range list {
		b.Add(metrics.AccessApps, 1, a.Type)
		b.Set(metrics.AccessAppInfo, 1, a.ID, a.Name, a.Type)
		for _, p := range a.Policies {
			for _, rule := range p.Include {
				if _, everyone := rule["everyone"]; everyone && p.Decision == "bypass" {
					b.Set(metrics.AccessBypass, 1, a.ID, a.Name)
				}
			}
		}
	}
	return b, nil
}

func (s *set) serviceTokens(ctx context.Context) (*metrics.Batch, error) {
	list, err := cloudflare.ListPages[struct {
		ID             string    `json:"id"`
		Name           string    `json:"name"`
		ExpiresAt      time.Time `json:"expires_at"`
		LastSeenAt     time.Time `json:"last_seen_at"`
		LeakReportedAt time.Time `json:"leak_reported_at"`
	}](ctx, s.c, s.c.Account("access/service_tokens"), nil, 100)
	if err != nil {
		return nil, err
	}
	b := metrics.NewBatch()
	for _, t := range list {
		setTime(b, metrics.ServiceTokenExpiry, t.ExpiresAt, t.ID, t.Name)
		setTime(b, metrics.ServiceTokenLastSeen, t.LastSeenAt, t.ID, t.Name)
		b.Set(metrics.ServiceTokenLeakReported, metrics.Bool(!t.LeakReportedAt.IsZero()), t.ID, t.Name)
	}
	return b, nil
}

func (s *set) accessCerts(ctx context.Context) (*metrics.Batch, error) {
	list, err := cloudflare.ListPages[struct {
		ID        string    `json:"id"`
		Name      string    `json:"name"`
		ExpiresOn time.Time `json:"expires_on"`
	}](ctx, s.c, s.c.Account("access/certificates"), nil, 100)
	if err != nil {
		return nil, err
	}
	b := metrics.NewBatch()
	for _, c := range list {
		setTime(b, metrics.AccessCertExpiry, c.ExpiresOn, c.ID, c.Name)
	}
	return b, nil
}

func (s *set) samlCerts(ctx context.Context) (*metrics.Batch, error) {
	list, err := cloudflare.ListPages[struct {
		UID     string `json:"uid"`
		Current struct {
			NotAfter time.Time `json:"not_after"`
		} `json:"current_certificate"`
	}](ctx, s.c, s.c.Account("access/saml_certificates"), nil, 100)
	if err != nil {
		return nil, err
	}
	b := metrics.NewBatch()
	for _, c := range list {
		setTime(b, metrics.SAMLCertExpiry, c.Current.NotAfter, c.UID)
	}
	return b, nil
}
