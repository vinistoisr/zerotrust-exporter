package collect

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/vinistoisr/zerotrust-exporter/v2/internal/cloudflare"
	"github.com/vinistoisr/zerotrust-exporter/v2/internal/metrics"
)

var tunnelStatuses = []string{"healthy", "degraded", "down", "inactive"}

type tunnel struct {
	ID              string    `json:"id"`
	Name            string    `json:"name"`
	Status          string    `json:"status"`
	ConnsInactiveAt time.Time `json:"conns_inactive_at"`
	// Cloudflare has deprecated this field, so its metrics are only exported
	// while it is still returned.
	Connections *[]struct {
		ClientID      string `json:"client_id"`
		ClientVersion string `json:"client_version"`
	} `json:"connections"`
}

func (s *set) tunnels(path, kind string) func(context.Context) (*metrics.Batch, error) {
	return func(ctx context.Context) (*metrics.Batch, error) {
		list, err := cloudflare.ListPages[tunnel](ctx, s.c, s.c.Account(path), query("is_deleted", "false"), 100)
		if err != nil {
			return nil, err
		}
		b := metrics.NewBatch()
		for _, t := range list {
			b.Set(metrics.TunnelsUp, metrics.Bool(t.Status == "healthy"), t.ID, t.Name, kind)
			for _, st := range tunnelStatuses {
				b.Set(metrics.TunnelStatus, metrics.Bool(t.Status == st), t.ID, t.Name, kind, st)
			}
			if t.Status == "down" {
				setTime(b, metrics.TunnelInactive, t.ConnsInactiveAt, t.ID, t.Name, kind)
			}
			if t.Connections == nil {
				continue
			}
			b.Set(metrics.TunnelConnections, float64(len(*t.Connections)), t.ID, t.Name, kind)
			seen := map[string]bool{}
			for _, conn := range *t.Connections {
				if !seen[conn.ClientID] {
					seen[conn.ClientID] = true
					b.Add(metrics.TunnelConnectors, 1, t.ID, t.Name, kind, conn.ClientVersion)
					setTime(b, metrics.TunnelRelease, releaseMonth(conn.ClientVersion), t.ID, t.Name, kind, conn.ClientVersion)
				}
			}
		}
		return b, nil
	}
}

// releaseMonth reads the date from a version such as 2026.11.1. It returns the
// zero time for anything else.
func releaseMonth(version string) time.Time {
	p := strings.Split(version, ".")
	if len(p) < 3 {
		return time.Time{}
	}
	y, err1 := strconv.Atoi(p[0])
	m, err2 := strconv.Atoi(p[1])
	if err1 != nil || err2 != nil || y < 2018 || y > 2100 || m < 1 || m > 12 {
		return time.Time{}
	}
	return time.Date(y, time.Month(m), 1, 0, 0, 0, 0, time.UTC)
}

func (s *set) tunnelRoutes(ctx context.Context) (*metrics.Batch, error) {
	list, err := cloudflare.ListPages[struct {
		TunnelID   string `json:"tunnel_id"`
		TunnelName string `json:"tunnel_name"`
	}](ctx, s.c, s.c.Account("teamnet/routes"), query("is_deleted", "false"), 100)
	if err != nil {
		return nil, err
	}
	b := metrics.NewBatch()
	for _, r := range list {
		b.Add(metrics.TunnelRoutes, 1, r.TunnelID, r.TunnelName)
	}
	return b, nil
}
