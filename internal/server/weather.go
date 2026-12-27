package server

import "sync/atomic"

// weatherTimers holds the three server-wide native countdowns under
// simulation ownership. The saved timers are independent of the rain
// and thunder intensities exposed to clients.
type weatherTimers struct {
	clear, rain, thunder int32
}

// isThundering answers the channeling weather_check the way vanilla's
// Level.isThundering does: the lerped thunder level must exceed 0.9 —
// the flags flip instantly but the level ramps 0.01/tick, so a bolt
// summoned right after /weather thunder still sees clear skies.
func (s *Server) isThundering() bool { return float64(s.effectiveThunderLevel()) > 0.9 }

// Expiration toggles a flag. The zero counter remains observable until
// the following admitted tick chooses the length of the new phase.
func (s *Server) weatherPhase(ticks int32, on *atomic.Bool, mode string) int32 {
	switch {
	case ticks > 1:
		return ticks - 1
	case ticks == 1:
		on.Store(!on.Load())
		return 0
	case on.Load():
		return s.defaultWeatherTicks(mode)
	default:
		return s.defaultWeatherTicks("clear")
	}
}

func (s *Server) advanceWeatherTimers() {
	w := &s.weatherTimers
	if w.clear > 0 {
		w.clear--
		// Clear holds both flags off and primes the next transition.
		w.rain, w.thunder = 1, 1
		if s.weatherRaining.Swap(false) {
			w.rain = 0
		}
		if s.weatherThunder.Swap(false) {
			w.thunder = 0
		}
		return
	}
	w.thunder = s.weatherPhase(w.thunder, &s.weatherThunder, "thunder")
	w.rain = s.weatherPhase(w.rain, &s.weatherRaining, "rain")
}

// The game rule gates the counters. Both intensities continue moving
// toward their respective flags, even while those counters are held.
func (s *Server) weatherTickStep() {
	beforeRain, beforeThunder := s.rainLevel(), s.thunderLevel()
	wasRaining := s.isRaining()
	if s.gameRuleBool("minecraft:advance_weather") {
		s.advanceWeatherTimers()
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

// The mode is a literal. A tab does not delimit it, and a second
// space starts a duration at an empty number. Validate before sampling
// a default or mutating the existing weather.
func weatherCommandSpacing(input string, at int, args []string) *reply {
	if input == "" {
		return nil
	}
	start, end := tokenBounds(input, at)
	if input[start:end] != "weather" || end == len(input) {
		return nil
	}
	if input[end] != ' ' {
		return errp(errAbsCmd("command.unknown.command", start))
	}
	if end+1 == len(input) {
		return errp(errAbsCmd("command.unknown.argument", end))
	}
	if input[end+1] == ' ' || input[end+1] == '\t' {
		return errp(errAbsCmd("command.unknown.argument", end+1))
	}
	if len(args) == 0 {
		return nil
	}
	switch args[0] {
	case "rain", "thunder", "clear":
	default:
		return nil
	}
	start, end = nextCommandArg(input, end)
	if end == len(input) {
		return nil
	}
	if input[end] != ' ' {
		return errp(errAbsCmd("command.unknown.argument", start))
	}
	if end+1 == len(input) {
		return errp(errAbsCmd("command.unknown.argument", end))
	}
	if input[end+1] == ' ' || input[end+1] == '\t' {
		return errp(errAbsCmd("parsing.float.expected", end+1))
	}
	if len(args) != 2 {
		return nil
	}
	_, end = nextCommandArg(input, end)
	if end == len(input) {
		return nil
	}
	if _, bad := tickDuration(args[1:]); bad != nil {
		return nil
	}
	if input[end] != ' ' {
		return errp(errAbsCmd("command.expected.separator", end))
	}
	if end+1 < len(input) {
		end++
	}
	return errp(errAbsCmd("command.unknown.argument", end))
}

// An omitted duration returns -1 to execute store, independently
// of the sampled duration written into the world's weather timers.
func (s *Server) defaultWeatherTicks(mode string) int32 {
	low, high := 12000, 180000
	switch mode {
	case "rain":
		high = 24000
	case "thunder":
		low, high = 3600, 15600
	}
	return int32(low + s.rng.intn(high-low+1))
}

func (s *Server) runWeather(player string, args []string) reply {
	if s.findSessionByName(player) == nil && s.commandFrame(player) == nil || s.permissionLevel(player) < 2 {
		return reply{comp: unknownCommand(), styled: true, fail: &failMark{}}
	}
	if len(args) == 0 {
		return errTokenEnd("command.unknown.command", 0)
	}
	switch args[0] {
	case "clear", "rain", "thunder":
	default:
		return errToken("command.unknown.argument", 1)
	}
	result := -1
	var ticks int32
	if len(args) == 1 {
		ticks = s.defaultWeatherTicks(args[0])
	} else {
		duration, bad := tickDuration(args[1:])
		if bad != nil {
			return *bad
		}
		ticks, result = int32(duration), int(duration)
	}
	s.setWeatherDurationOwned(ticks, args[0] != "clear", args[0] == "thunder")
	r := opsEchoReply(translatable("commands.weather.set." + args[0]))
	r.result, r.hasResult = result, true
	return r
}
