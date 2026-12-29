package server

import (
	"math"
	"slices"

	"mc-go/internal/world"
)

// 26.2's environment attribute registry includes compound, color,
// boolean and enum values alongside the numeric attributes. The
// registry and conversion failures have different diagnostics.
func environmentModifierNumber(n *snbtTag) (any, modifierIssue) {
	key, msg := modifierString(n, "attribute")
	if msg == "" {
		msg = componentIdentifierFailure(key)
	}
	if msg != "" {
		return nil, modFailure(msg)
	}
	id := echoItemID(key)
	if !slices.Contains(javaBuiltinRegistryFacts[ProtocolVersion]["minecraft:environment_attribute"], id) {
		return nil, modFailure("Unknown registry key in ResourceKey[minecraft:root / minecraft:environment_attribute]: " + id)
	}
	sample, ok := environmentNumberReaders[id]
	if !ok {
		return nil, modFailure(id + " cannot be converted to a number")
	}
	return itemNumber(func(src modifierSource) (int32, float32) {
		if src.server == nil {
			return 0, 0
		}
		d := src.server.dimOf(src.player)
		if d == nil {
			return 0, 0
		}
		v := sample(src, d)
		return roundedLootNumber(v), v
	}), modifierIssue{}
}

type environmentNumberReader func(modifierSource, *dimension) float32

func constantEnvironmentNumber(v float32) environmentNumberReader {
	return func(modifierSource, *dimension) float32 { return v }
}

// Only the Overworld has the day and moon timelines. Other dimensions
// use the registry default unless their dimension type overrides it.
func daylightNumber(other float32, read func(*Server, int) float32) environmentNumberReader {
	return func(src modifierSource, d *dimension) float32 {
		if d.name != dimOverworld {
			return other
		}
		tick := int(src.server.dayTime() % 24000)
		if tick < 0 {
			tick += 24000
		}
		return read(src.server, tick)
	}
}

func (src modifierSource) biome(d *dimension) string {
	p := src.server.execOrigin(src.player)
	// Environment values use the source's unzoomed biome cell.
	return src.server.roughBiomeAt(d, world.Pos{X: int(math.Floor(p[0])), Y: int(math.Floor(p[1])), Z: int(math.Floor(p[2]))})
}

var environmentNumberReaders = map[string]environmentNumberReader{
	"minecraft:audio/music_volume": func(src modifierSource, d *dimension) float32 {
		if src.biome(d) == "minecraft:pale_garden" {
			return 0
		}
		return 1
	},
	"minecraft:gameplay/cat_waking_up_gift_chance": daylightNumber(0, func(s *Server, _ int) float32 { return float32(s.catGiftChance()) }),
	"minecraft:gameplay/sky_light_level": func(src modifierSource, d *dimension) float32 {
		return src.server.environmentSkyLevel(d)
	},
	"minecraft:gameplay/surface_slime_spawn_chance": daylightNumber(0, func(s *Server, _ int) float32 {
		day := (s.dayTime()%192000 + 192000) % 192000 / 24000
		return float32(max(4-day, day-4)) * 0.125
	}),
	"minecraft:gameplay/turtle_egg_hatch_chance": daylightNumber(0.002, func(_ *Server, tick int) float32 {
		if tick >= 21062 && tick < 21905 {
			return 1
		}
		return 0.002
	}),
	"minecraft:visual/cloud_fog_end_distance": constantEnvironmentNumber(2048),
	"minecraft:visual/cloud_height":           constantEnvironmentNumber(192.33),
	"minecraft:visual/fog_end_distance": func(_ modifierSource, d *dimension) float32 {
		if d.name == dimNether {
			return 96
		}
		return 1024
	},
	"minecraft:visual/fog_start_distance": func(_ modifierSource, d *dimension) float32 {
		if d.name == dimNether {
			return 10
		}
		return 0
	},
	"minecraft:visual/moon_angle":           daylightNumber(0, func(_ *Server, tick int) float32 { return 180 + environmentSkyAngle(tick) }),
	"minecraft:visual/sky_fog_end_distance": constantEnvironmentNumber(512),
	"minecraft:visual/sky_light_factor": daylightNumber(0, func(s *Server, tick int) float32 {
		return s.weatherSkyBlend(environmentDaySample(tick, visualLightFrames), 0.24)
	}),
	"minecraft:visual/star_angle": daylightNumber(0, func(_ *Server, tick int) float32 { return environmentSkyAngle(tick) }),
	"minecraft:visual/star_brightness": daylightNumber(0, func(s *Server, tick int) float32 {
		return s.blendWeatherLight(environmentDaySample(tick, starFrames), 0, 1, 1)
	}),
	"minecraft:visual/sun_angle": daylightNumber(0, func(_ *Server, tick int) float32 { return environmentSkyAngle(tick) }),
	"minecraft:visual/water_fog_end_distance": func(src modifierSource, d *dimension) float32 {
		switch src.biome(d) {
		case "minecraft:swamp", "minecraft:mangrove_swamp":
			return 96 * float32(0.85)
		}
		return 96
	},
	"minecraft:visual/water_fog_start_distance": constantEnvironmentNumber(-8),
}

// The key times and easing controls are measured from the 26.2 day
// timeline. Both tracks interpolate across the midnight boundary.
type environmentKeyframe struct {
	tick  int
	value float32
}

var visualLightFrames = []environmentKeyframe{{730, 1}, {11270, 1}, {13140, 0.24}, {22860, 0.24}}
var starFrames = []environmentKeyframe{
	{92, 0.037}, {627, 0}, {11373, 0}, {11732, 0.016}, {11959, 0.044}, {12399, 0.143},
	{12729, 0.258}, {13228, 0.5}, {22772, 0.5}, {23032, 0.364}, {23356, 0.225}, {23758, 0.101},
}

func environmentDaySample(tick int, keys []environmentKeyframe) float32 {
	a := keys[len(keys)-1]
	a.tick -= 24000
	for _, b := range keys {
		if tick < b.tick {
			return keyframeValue(tick, a, b)
		}
		a = b
	}
	b := keys[0]
	b.tick += 24000
	return keyframeValue(tick, a, b)
}

func keyframeValue(tick int, a, b environmentKeyframe) float32 {
	f := float32(tick-a.tick) / float32(b.tick-a.tick)
	return a.value + float32(f*(b.value-a.value))
}

// The angle wraps at noon. The easing curve maps its parameter to
// both elapsed time and angle. Solve the time coordinate first using
// single precision, including the server's sampling tolerance.
func environmentSkyAngle(tick int) float32 {
	x := float32((tick+18000)%24000) / 24000
	const tolerance = 1e-5
	t := x
	for range 4 {
		diff := skyCurveX.value(t) - x
		if diff > -tolerance && diff < tolerance {
			return 360 * skyCurveY.value(t)
		}
		step := diff / skyCurveX.slope(t)
		t -= max(float32(-0.25), min(float32(0.25), step))
	}
	lo, hi := float32(0), float32(1)
	for lo < hi {
		t = (lo + hi) / 2
		diff := skyCurveX.value(t) - x
		if diff > -tolerance && diff < tolerance || t == lo || t == hi {
			break
		}
		if diff < 0 {
			lo = t
		} else {
			hi = t
		}
	}
	return 360 * skyCurveY.value(t)
}

type skyCubic struct{ a, b, c float32 }

func skyCurve(p, q float32) skyCubic {
	return skyCubic{float32(3*p) - float32(3*q) + 1, float32(-6*p) + float32(3*q), 3 * p}
}
func (c skyCubic) value(t float32) float32 {
	return float32((float32((float32(c.a*t)+c.b)*t) + c.c) * t)
}

func (c skyCubic) slope(t float32) float32 { return float32((float32(3*c.a*t)+2*c.b)*t) + c.c }

var skyCurveX = skyCurve(0.362, 0.638)
var skyCurveY = skyCurve(0.241, 0.759)
