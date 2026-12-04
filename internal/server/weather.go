package server

import (
	"math"
	"strconv"
	"strings"
	"sync/atomic"
)

// weatherTimers holds the three server-wide native countdowns under
// simulation ownership. The saved timers are independent of the rain
// and thunder intensities exposed to clients.
type weatherTimers struct {
	clear, rain, thunder int32
}

// weatherDefaultTicks is the fixed duration used when /weather omits
// one; vanilla rolls a uniform provider per mode instead.
const weatherDefaultTicks = 5 * 60 * 20

// isThundering answers the channeling weather_check the way vanilla's
// Level.isThundering does: the lerped thunder level must exceed 0.9 —
// the flags flip instantly but the level ramps 0.01/tick, so a bolt
// summoned right after /weather thunder still sees clear skies.
func (s *Server) isThundering() bool { return float64(s.effectiveThunderLevel()) > 0.9 }

// weatherTickStep advances explicit countdowns and lerps both intensity
// levels toward their flags at 0.01 per tick. This retains the command
// expiry policy of clearing the corresponding flag.
func (s *Server) weatherTickStep() {
	beforeRain, beforeThunder := s.rainLevel(), s.thunderLevel()
	wasRaining := s.isRaining()
	if s.weatherTimers.clear > 0 {
		s.weatherTimers.clear--
	}
	if s.weatherTimers.rain > 0 {
		s.weatherTimers.rain--
		if s.weatherTimers.rain == 0 {
			s.weatherRaining.Store(false)
		}
	}
	if s.weatherTimers.thunder > 0 {
		s.weatherTimers.thunder--
		if s.weatherTimers.thunder == 0 {
			s.weatherThunder.Store(false)
		}
	}
	s.lerpWeather(&s.weatherRain, s.weatherRaining.Load())
	s.lerpWeather(&s.weatherThundLv, s.weatherThunder.Load())
	rain, thunder := s.rainLevel(), s.thunderLevel()
	if rain != beforeRain {
		s.broadcastWeatherLevel(7, rain)
	}
	if thunder != beforeThunder {
		s.broadcastWeatherLevel(8, thunder)
	}
	if raining := s.isRaining(); raining != wasRaining {
		event := byte(2)
		if raining {
			event = 1
		}
		s.broadcastGameEvent(event, 0)
		s.broadcastGameEvent(7, rain)
		s.broadcastGameEvent(8, thunder)
	}
}

// lerpWeather advances one independently rounded float32 step.
func (s *Server) lerpWeather(level *atomic.Int32, on bool) {
	value := weatherLevel(level)
	if on {
		value = min(value+float32(0.01), float32(1))
	} else {
		value = max(value-float32(0.01), float32(0))
	}
	setWeatherLevel(level, value)
}

// setWeatherDurationOwned applies the explicit command or test preset.
// Clear weather sets its own timer. Rain and thunder share the requested
// duration while storing their flags separately.
func (s *Server) setWeatherDurationOwned(duration int32, raining, thundering bool) {
	timers := weatherTimers{clear: duration}
	if raining {
		timers = weatherTimers{rain: duration, thunder: duration}
	}
	s.weatherTimers = timers
	s.weatherRaining.Store(raining)
	s.weatherThunder.Store(thundering)
}

// runWeather implements /weather <clear|rain|thunder> [duration] and
// sends the commands.weather.set.* reply to the issuer and admins.
func (s *Server) runWeather(player string, args []string) reply {
	sess := s.findSessionByName(player)
	if sess == nil && s.commandFrame(player) == nil || s.permissionLevel(player) < 2 {
		return reply{comp: unknownCommand(), styled: true, fail: &failMark{}}
	}
	if len(args) == 0 {
		return errTokenEnd("command.unknown.command", 1)
	}
	var rain, thunder bool
	switch args[0] {
	case "clear":
	case "rain":
		rain = true
	case "thunder":
		rain, thunder = true, true
	default:
		// The modes are brigadier literals — a bad word fails the
		// dispatch itself.
		return errTokenEnd("command.unknown.command", 1)
	}
	ticks := int32(weatherDefaultTicks)
	if len(args) > 1 {
		v, ok := parseWeatherDuration(args[1])
		if !ok {
			return errTokenEnd("command.unknown.command", 1)
		}
		ticks = v
	}
	if len(args) > 2 {
		return errToken("command.unknown.argument", 3)
	}
	s.setWeatherDurationOwned(ticks, rain, thunder)
	msg := translatable("commands.weather.set." + args[0])
	return opsEchoReply(msg)
}

// parseWeatherDuration retains the existing command grammar. Clamp the
// final duration to the signed timer range used by native SavedData.
func parseWeatherDuration(s string) (int32, bool) {
	unit := int64(20)
	num := s
	if strings.HasSuffix(s, "t") {
		unit = 1
		num = strings.TrimSuffix(s, "t")
	} else if strings.HasSuffix(s, "s") {
		num = strings.TrimSuffix(s, "s")
	} else if strings.HasSuffix(s, "d") {
		unit = 24000 * 20
		num = strings.TrimSuffix(s, "d")
	}
	v, err := strconv.ParseInt(num, 10, 64)
	if err != nil || v < 1 || v > 1000000 {
		return 0, false
	}
	return int32(min(v*unit, math.MaxInt32)), true
}
