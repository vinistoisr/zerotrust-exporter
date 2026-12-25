package collect

import (
	"context"
	"strconv"
	"time"

	"github.com/vinistoisr/zerotrust-exporter/v2/internal/metrics"
)

func (s *set) gatewayRules(ctx context.Context) (*metrics.Batch, error) {
	var rules []struct {
		ID        string    `json:"id"`
		Name      string    `json:"name"`
		Action    string    `json:"action"`
		Enabled   bool      `json:"enabled"`
		DeletedAt time.Time `json:"deleted_at"`
		Warning   string    `json:"warning_status"`
	}
	// This endpoint is not paginated.
	if _, err := s.c.Get(ctx, s.c.Account("gateway/rules"), nil, &rules); err != nil {
		return nil, err
	}
	b := metrics.NewBatch()
	for _, r := range rules {
		if !r.DeletedAt.IsZero() {
			continue
		}
		b.Add(metrics.GatewayRules, 1, r.Action, strconv.FormatBool(r.Enabled))
		if r.Warning != "" {
			b.Set(metrics.GatewayRuleWarn, 1, r.ID, r.Name)
		}
	}
	return b, nil
}

func (s *set) gatewayCerts(ctx context.Context) (*metrics.Batch, error) {
	var certs []struct {
		ID        string    `json:"id"`
		Type      string    `json:"type"`
		InUse     bool      `json:"in_use"`
		ExpiresOn time.Time `json:"expires_on"`
	}
	if _, err := s.c.Get(ctx, s.c.Account("gateway/certificates"), nil, &certs); err != nil {
		return nil, err
	}
	b := metrics.NewBatch()
	for _, c := range certs {
		setTime(b, metrics.GatewayCertExpiry, c.ExpiresOn, c.ID, c.Type, strconv.FormatBool(c.InUse))
	}
	return b, nil
}
