package main

// Weather that follows the server's own load. A quiet server has a clear
// sky; as players arrive and computers work harder the wind rises, clouds
// gather and lightning comes more often; a server that is struggling to
// keep time is in a full storm. The server only works out one number (the
// weather level, 0 to 1) and sends it; clients do all the drawing, so the
// weather never adds to the load it reports.

import (
	"fmt"
	"math"
	"sync/atomic"
	"time"
)

const (
	weatherPlayers = 12.0 // this many players is "busy" on their own
	weatherLua     = 8.0  // as is this many computers using their whole budget
	weatherSettle  = 45.0 // seconds the weather takes to follow a change in load
)

// luaBusy counts, since it was last read, how many times a Lua program used
// up a whole tick's budget.
var luaBusy atomic.Int64

type weather struct {
	on       bool
	level    float64 // 0 calm .. 1 tempest, smoothed
	forced   float64 // an admin's override (-1 = follow the load)
	sent     uint8
	sentAt   time.Time
	tickWork float64 // share of each tick spent working (smoothed)
	// what the level was last made from, for the status line
	fromPlayers, fromLua, fromStrain float64
}

func weatherName(level float64) string {
	switch {
	case level < 0.2:
		return "calm"
	case level < 0.45:
		return "breezy"
	case level < 0.7:
		return "stormy"
	}
	return "tempest"
}

// noteTick records how long a tick took to do its work.
func (w *weather) noteTick(d time.Duration) {
	share := float64(d) / float64(time.Second/ticksPerSecond)
	w.tickWork += (share - w.tickWork) * 0.05
}

// weatherTick runs once a second: measure the load, let the weather drift
// towards it, and tell everyone when it has changed enough to notice.
func (s *server) weatherTick(now time.Time) {
	w := &s.weather
	busy := float64(luaBusy.Swap(0)) / ticksPerSecond // computers' worth of flat-out Lua
	w.fromPlayers = math.Min(1, float64(len(s.players))/weatherPlayers)
	w.fromLua = math.Min(1, busy/weatherLua)
	w.fromStrain = math.Min(1, math.Max(0, (w.tickWork-0.2)/0.6)) // ticks taking over a fifth of their time
	target := math.Max(w.fromStrain, math.Min(1, 0.45*w.fromPlayers+0.55*w.fromLua))
	if w.forced >= 0 {
		target = w.forced
		w.level += (target - w.level) * 0.25 // an override takes hold quickly
	} else {
		w.level += (target - w.level) / weatherSettle
	}
	if !w.on {
		w.level = 0
	}
	b := uint8(math.Round(w.level * 255))
	if diff := int(b) - int(w.sent); diff >= 3 || diff <= -3 || (b != w.sent && now.Sub(w.sentAt) > 10*time.Second) {
		w.sent, w.sentAt = b, now
		s.broadcast(weatherMsg(b))
	}
}

func weatherMsg(level uint8) []byte {
	m := newMsg(MsgWeather)
	m.u8(level)
	return m.done()
}

func (s *server) weatherReport() string {
	w := &s.weather
	if !w.on {
		return "weather is off (-weather=false)"
	}
	how := "following the load"
	if w.forced >= 0 {
		how = fmt.Sprintf("held at %.0f%% (weather auto lets it follow the load again)", w.forced*100)
	}
	return fmt.Sprintf("weather: %s, %.0f%%, %s | players %.0f%%, Lua %.0f%%, strain %.0f%% (ticks use %.0f%% of their time)",
		weatherName(w.level), w.level*100, how, w.fromPlayers*100, w.fromLua*100, w.fromStrain*100, w.tickWork*100)
}

// weatherCommand handles "weather", "weather auto" and "weather <0-100>".
func (s *server) weatherCommand(args []string) string {
	if len(args) > 0 {
		var pct float64
		if args[0] == "auto" {
			s.weather.forced = -1
		} else if _, err := fmt.Sscanf(args[0], "%f", &pct); err == nil && pct >= 0 && pct <= 100 {
			s.weather.forced = pct / 100
		} else {
			return "usage: weather | weather auto | weather <0-100>"
		}
	}
	return s.weatherReport()
}
