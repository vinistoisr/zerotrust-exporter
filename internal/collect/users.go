package collect

import (
	"context"
	"log/slog"
	"strconv"
	"strings"

	"github.com/vinistoisr/zerotrust-exporter/v2/internal/cloudflare"
	"github.com/vinistoisr/zerotrust-exporter/v2/internal/metrics"
)

func (s *set) users(ctx context.Context) (*metrics.Batch, error) {
	list, err := cloudflare.ListPages[struct {
		ID          string `json:"id"`
		Email       string `json:"email"`
		AccessSeat  bool   `json:"access_seat"`
		GatewaySeat bool   `json:"gateway_seat"`
	}](ctx, s.c, s.c.Account("access/users"), nil, 1000)
	if err != nil {
		return nil, err
	}

	connected := map[string]bool{}
	if s.opt.PersonalData && s.opt.Enabled("devices") {
		// Seat counts are still useful if the device list is unavailable,
		// and devices_connected already reports that failure.
		if devs, err := s.connectedDevices(ctx); err != nil {
			slog.Debug("no device list for zerotrust_users_up", "error", err)
		} else {
			for _, d := range devs {
				connected[strings.ToLower(d.PersonEmail)] = true
			}
		}
	}

	b := metrics.NewBatch()
	var access, gateway, either float64
	for _, u := range list {
		access += metrics.Bool(u.AccessSeat)
		gateway += metrics.Bool(u.GatewaySeat)
		either += metrics.Bool(u.AccessSeat || u.GatewaySeat)
		if u.Email != "" && connected[strings.ToLower(u.Email)] {
			b.Set(metrics.UsersUp, 1, strconv.FormatBool(u.GatewaySeat), strconv.FormatBool(u.AccessSeat), u.ID, u.Email)
		}
	}
	b.Set(metrics.Users, float64(len(list)))
	b.Set(metrics.SeatsUsed, access, "access")
	b.Set(metrics.SeatsUsed, gateway, "gateway")
	b.Set(metrics.SeatsUsed, either, "any")
	return b, nil
}

func (s *set) userRisk(ctx context.Context) (*metrics.Batch, error) {
	b := metrics.NewBatch()
	for _, l := range []string{"low", "medium", "high"} {
		b.Set(metrics.RiskUsers, 0, l)
	}
	for page := 1; ; page++ {
		var r struct {
			Users []struct {
				Level string `json:"max_risk_level"`
			} `json:"users"`
		}
		info, err := s.c.Get(ctx, s.c.Account("zt_risk_scoring/summary"),
			query("page", strconv.Itoa(page), "per_page", "100"), &r)
		if err != nil {
			return nil, err
		}
		for _, u := range r.Users {
			b.Add(metrics.RiskUsers, 1, u.Level)
		}
		if len(r.Users) < 100 || info == nil || page*100 >= info.TotalCount {
			return b, nil
		}
	}
}
