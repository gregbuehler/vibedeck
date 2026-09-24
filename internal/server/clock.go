package server

import (
	"fmt"
	"time"
	_ "time/tzdata"

	"github.com/gregbuehler/vibedeckd/internal/types"
)

type clockZone struct {
	location string
	fallback string
	color    string
}

var worldClockZones = []clockZone{
	{location: "America/Los_Angeles", fallback: "PACIFIC", color: "#1c3150"},
	{location: "America/New_York", fallback: "EASTERN", color: "#2d2b50"},
	{location: "UTC", fallback: "ZULU", color: "#24323a"},
}

func (s *Server) clockLoop() {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for now := range tick.C {
		s.mu.RLock()
		bindings := append([]types.Binding(nil), s.config.Bindings...)
		s.mu.RUnlock()
		for _, binding := range bindings {
			if binding.Plugin == "vibedeck.world-clock" {
				s.setFeedback(s.clockFeedback(binding, now))
			}
		}
	}
}

func (s *Server) rotateClock(binding types.Binding, event types.Event) {
	delta, _ := event.Data["delta"].(float64)
	if delta == 0 {
		return
	}
	direction := 1
	if delta < 0 {
		direction = -1
	}
	key := stockBindingKey(binding)
	s.mu.Lock()
	index := s.clockZones[key]
	index = (index + direction + len(worldClockZones)) % len(worldClockZones)
	s.clockZones[key] = index
	s.mu.Unlock()
	s.setFeedback(s.clockFeedback(binding, time.Now()))
}

func (s *Server) clockFeedback(binding types.Binding, now time.Time) types.Feedback {
	key := stockBindingKey(binding)
	s.mu.Lock()
	index := s.clockZones[key]
	if index < 0 || index >= len(worldClockZones) {
		index = 0
		s.clockZones[key] = index
	}
	s.mu.Unlock()
	zone := worldClockZones[index]
	location, err := time.LoadLocation(zone.location)
	if err != nil {
		location = time.UTC
	}
	local := now.In(location)
	name, _ := local.Zone()
	if zone.location == "UTC" {
		name = "ZULU"
	} else if name == "" {
		name = zone.fallback
	}
	clock := local.Format("3:04:05 PM")
	date := local.Format("Mon Jan 2")
	label := fmt.Sprintf("%s\n%s\n%s", name, clock, date)
	return types.Feedback{
		Page: binding.Page, Control: binding.Control, Index: binding.Index,
		Label: label, Value: label, Color: zone.color,
		Display: &types.Display{Kind: "clock", Title: name, Primary: clock, Secondary: date},
	}
}
