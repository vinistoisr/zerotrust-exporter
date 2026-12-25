package collect

import (
	"context"
	"strings"
	"time"

	"github.com/vinistoisr/zerotrust-exporter/v2/internal/cloudflare"
	"github.com/vinistoisr/zerotrust-exporter/v2/internal/metrics"
)

const fleetWindow = 10 * time.Minute

type fleetDevice struct {
	DeviceID    string   `json:"deviceId"`
	DeviceName  string   `json:"deviceName"`
	PersonEmail string   `json:"personEmail"`
	Colo        string   `json:"colo"`
	Mode        string   `json:"mode"`
	Platform    string   `json:"platform"`
	Status      string   `json:"status"`
	Version     string   `json:"version"`
	CPU         *float64 `json:"cpuPct"`
	RAM         *float64 `json:"ramUsedPct"`
	Disk        *float64 `json:"diskUsagePct"`
	Battery     *float64 `json:"batteryPct"`
	Wifi        *float64 `json:"wifiStrengthDbm"`
}

// connectedDevices lists connected devices. The devices and users collectors
// both need it, so the result is shared for a short time.
func (s *set) connectedDevices(ctx context.Context) ([]fleetDevice, error) {
	s.fleetMu.Lock()
	defer s.fleetMu.Unlock()
	if s.fleetErr == nil && !s.fleetTime.IsZero() && time.Since(s.fleetTime) < s.opt.Interval*9/10 {
		return s.fleet, nil
	}
	now := s.opt.Now().UTC()
	all, err := cloudflare.ListPages[fleetDevice](ctx, s.c, s.c.Account("dex/fleet-status/devices"), query(
		"from", now.Add(-fleetWindow).Format(time.RFC3339),
		"to", now.Format(time.RFC3339),
		"source", "last_seen",
		"status", "connected",
		"sort_by", "device_id",
	), 50)
	s.fleet, s.fleetErr, s.fleetTime = nil, err, time.Now()
	for _, d := range all {
		if strings.EqualFold(d.Status, "connected") {
			s.fleet = append(s.fleet, d)
		}
	}
	return s.fleet, err
}

func (s *set) devicesConnected(ctx context.Context) (*metrics.Batch, error) {
	list, err := s.connectedDevices(ctx)
	if err != nil {
		return nil, err
	}
	b := metrics.NewBatch()
	for _, d := range list {
		b.Set(metrics.DevicesUp, 1, d.DeviceID, d.DeviceName, d.PersonEmail, d.Colo, d.Mode, d.Platform, d.Version)
		if !s.opt.DeviceHealth {
			continue
		}
		for def, v := range map[*metrics.Def]*float64{
			metrics.DeviceCPU: d.CPU, metrics.DeviceRAM: d.RAM, metrics.DeviceDisk: d.Disk,
			metrics.DeviceBattery: d.Battery, metrics.DeviceWifi: d.Wifi,
		} {
			if v != nil {
				b.Set(def, *v, d.DeviceID, d.DeviceName)
			}
		}
	}
	return b, nil
}

type fleetCount struct {
	Value string  `json:"value"`
	Total float64 `json:"uniqueDevicesTotal"`
}

func (s *set) devicesSummary(ctx context.Context) (*metrics.Batch, error) {
	var live struct {
		DeviceStats struct {
			ByStatus   []fleetCount `json:"byStatus"`
			ByMode     []fleetCount `json:"byMode"`
			ByPlatform []fleetCount `json:"byPlatform"`
			ByVersion  []fleetCount `json:"byVersion"`
			ByColo     []fleetCount `json:"byColo"`
		} `json:"deviceStats"`
	}
	if _, err := s.c.Get(ctx, s.c.Account("dex/fleet-status/live"), query("since_minutes", "10"), &live); err != nil {
		return nil, err
	}
	b := metrics.NewBatch()
	// Zero, not absent, when nothing is connected, so alerts can fire.
	b.Set(metrics.DevicesByStatus, 0, "connected")
	add := func(def *metrics.Def, counts []fleetCount) {
		for _, c := range counts {
			b.Set(def, c.Total, c.Value)
		}
	}
	add(metrics.DevicesByStatus, live.DeviceStats.ByStatus)
	add(metrics.DevicesByMode, live.DeviceStats.ByMode)
	add(metrics.DevicesByPlatform, live.DeviceStats.ByPlatform)
	add(metrics.DevicesByVersion, live.DeviceStats.ByVersion)
	add(metrics.DevicesByColo, live.DeviceStats.ByColo)
	return b, nil
}

func (s *set) devicesRegistered(ctx context.Context) (*metrics.Batch, error) {
	list, err := cloudflare.ListCursor[struct {
		ID         string    `json:"id"`
		Name       string    `json:"name"`
		DeviceType string    `json:"device_type"`
		LastSeenAt time.Time `json:"last_seen_at"`
	}](ctx, s.c, s.c.Account("devices/physical-devices"), nil, 100)
	if err != nil {
		return nil, err
	}
	b := metrics.NewBatch()
	for _, d := range list {
		b.Add(metrics.DevicesRegistered, 1, d.DeviceType)
		if s.opt.PersonalData {
			setTime(b, metrics.DeviceLastSeen, d.LastSeenAt, d.ID, d.Name, d.DeviceType)
		}
	}
	return b, nil
}

func (s *set) globalDisconnect(ctx context.Context) (*metrics.Batch, error) {
	var r struct {
		Disconnect bool `json:"disconnect"`
	}
	if _, err := s.c.Get(ctx, s.c.Account("devices/resilience/disconnect"), nil, &r); err != nil {
		return nil, err
	}
	b := metrics.NewBatch()
	b.Set(metrics.GlobalDisconnect, metrics.Bool(r.Disconnect))
	return b, nil
}
