package server

import (
	"errors"
	"log"
	"os"
	"path/filepath"
)

type nativeWeatherSnapshot struct {
	timers              weatherTimers
	raining, thundering bool
}

func nativeWeatherPath(worldDir string) string {
	return filepath.Join(worldDir, "data", "minecraft", "weather.dat")
}

// loadNativeWeather restores the shared weather before client admission.
// The file saves flags and timers. A cold level initializes its visible
// strengths from the restored rain and thunder flags.
func (s *Server) loadNativeWeather() {
	path := nativeWeatherPath(s.WorldDir)
	data, err := readNativeSavedDataPayload(path)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			log.Printf("load weather %s: %v", path, err)
		}
		return
	}
	clear, clearOK := data["clear_weather_time"].(int32)
	rain, rainOK := data["rain_time"].(int32)
	thunder, thunderOK := data["thunder_time"].(int32)
	raining, rainingOK := data["raining"].(int8)
	thundering, thunderingOK := data["thundering"].(int8)
	if !clearOK || !rainOK || !thunderOK || !rainingOK || !thunderingOK {
		log.Printf("load weather %s: invalid SavedData", path)
		return
	}
	s.weatherTimers = weatherTimers{clear: clear, rain: rain, thunder: thunder}
	s.weatherRaining.Store(raining != 0)
	s.weatherThunder.Store(thundering != 0)
	var rainLevel, thunderLevel float32
	if raining != 0 {
		rainLevel = 1
		if thundering != 0 {
			thunderLevel = 1
		}
	}
	setWeatherLevel(&s.weatherRain, rainLevel)
	setWeatherLevel(&s.weatherThundLv, thunderLevel)
}

func (snapshot nativeWeatherSnapshot) write(worldDir string) error {
	path := nativeWeatherPath(worldDir)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return writeNativeSavedDataPayload(path, map[string]any{
		"clear_weather_time": snapshot.timers.clear,
		"rain_time":          snapshot.timers.rain,
		"thunder_time":       snapshot.timers.thunder,
		"raining":            nbtBool(snapshot.raining),
		"thundering":         nbtBool(snapshot.thundering),
	})
}
