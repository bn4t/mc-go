package server

import (
	"testing"

	"mc-go/internal/world"
)

func TestModifierEnvironmentRegistry(t *testing.T) {
	const reg = "minecraft:environment_attribute"
	keys := javaBuiltinRegistryFacts[ProtocolVersion][reg]
	if len(keys) != 48 || len(environmentNumberReaders) != 17 {
		t.Fatalf("registered %d numeric %d", len(keys), len(environmentNumberReaders))
	}
	const prefix = "{function:'set_count',count:{type:'environment_attribute',attribute:'"
	accepted := 0
	for _, id := range keys {
		_, _, ok := parseItemModifier(prefix+id+"'}}", 1)
		if ok {
			accepted++
		}
		if ok != (environmentNumberReaders[id] != nil) {
			t.Errorf("%s parsed %t", id, ok)
		}
	}
	if accepted != 17 {
		t.Errorf("numeric values accepted for %d keys", accepted)
	}
	for _, id := range []string{"other:gameplay/sky_light_level", "unknown", "visual/sky_color", "gameplay/bed_rule", "audio/background_music", "Visual/cloud_height"} {
		if _, _, ok := parseItemModifier(prefix+id+"'}}", 1); ok {
			t.Errorf("accepted %q", id)
		}
	}
}

func TestModifierEnvironmentClocks(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	src := modifierSource{server: s}
	d := s.dims[dimOverworld]
	for _, tc := range []struct {
		key  string
		tick int64
		want float32
	}{
		{"gameplay/cat_waking_up_gift_chance", 361, 0.7},
		{"gameplay/cat_waking_up_gift_chance", 362, 0},
		{"gameplay/cat_waking_up_gift_chance", 23666, 0},
		{"gameplay/cat_waking_up_gift_chance", 23667, 0.7},
		{"gameplay/turtle_egg_hatch_chance", 21061, 0.002},
		{"gameplay/turtle_egg_hatch_chance", 21062, 1},
		{"gameplay/turtle_egg_hatch_chance", 21904, 1},
		{"gameplay/turtle_egg_hatch_chance", 21905, 0.002},
		{"gameplay/surface_slime_spawn_chance", 23999, 0.5},
		{"gameplay/surface_slime_spawn_chance", 24000, 0.375},
		{"gameplay/surface_slime_spawn_chance", 96000, 0},
		{"gameplay/surface_slime_spawn_chance", 168000, 0.375},
		{"gameplay/surface_slime_spawn_chance", 192000, 0.5},
		{"visual/sky_light_factor", 730, 1},
		{"visual/sky_light_factor", 13140, 0.24},
		{"visual/star_brightness", 92, 0.037},
		{"visual/star_brightness", 23758, 0.101},
		{"visual/cloud_height", 12000, 192.33},
	} {
		s.setDayTime(tc.tick)
		if got := environmentNumberReaders["minecraft:"+tc.key](src, d); got != tc.want {
			t.Errorf("%s at %d is %.9g, want %.9g", tc.key, tc.tick, got, tc.want)
		}
	}
	// Precisely where the number provider rounds up, natural spawning
	// still uses the truncated difference from full sky light.
	for _, tc := range []struct {
		tick  int64
		count int32
		dark  int
	}{{51, 14, 0}, {52, 15, 0}, {133, 15, 0}, {13000, 8, 6}, {13670, 4, 11}} {
		s.setDayTime(tc.tick)
		v := s.environmentSkyLevel(d)
		if roundedLootNumber(v) != tc.count || s.spawnSkyDarken(d) != tc.dark {
			t.Errorf("sky at %d = %g, want count %d darkness %d", tc.tick, v, tc.count, tc.dark)
		}
	}
}

type modifierBiomeColumn struct{ cell *world.BaseChunk }

func (p modifierBiomeColumn) ProvideChunk(int, int) *world.BaseChunk { return p.cell }

func TestModifierEnvironmentBiome(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	d := s.dims[dimOverworld]
	p := placeSession(t, s, "SourceCells", -0.1, -58.25, 5.5)
	p.active.Store(true)
	p.spawned.Store(true)
	src := modifierSource{server: s, player: "SourceCells"}
	c := &world.BaseChunk{MinY: -64, Height: 16, Sections: make([][]world.Block, 1), Biomes: make([]string, 64)}
	// In the column at (-1,0), local (15,5,5) is quart (3,1,1).
	c.Biomes[1*16+1*4+3] = "minecraft:swamp"
	t.Cleanup(d.w.Stop)
	d.w = world.NewProvided(nil, 1, modifierBiomeColumn{c})
	fog := environmentNumberReaders["minecraft:visual/water_fog_end_distance"]
	volume := environmentNumberReaders["minecraft:audio/music_volume"]
	if v := fog(src, d); v != 96*float32(0.85) || volume(src, d) != 1 {
		t.Fatalf("generated cell %q at %v: fog %g", src.biome(d), s.execOrigin(src.player), v)
	}
	d.biomesMu.Lock()
	d.biomes = map[[3]int]string{{-1, -15, 1}: "minecraft:pale_garden"}
	d.biomesMu.Unlock()
	if v := fog(src, d); v != 96 || volume(src, d) != 0 {
		t.Fatalf("edited cell %q: fog %g", src.biome(d), v)
	}
}

func TestModifierSkyAngles(t *testing.T) {
	// Recover these values from the wear of a 2^24-use tool after
	// subtracting the whole degrees in TestItemAngleNumbersParity.
	for _, tc := range []struct {
		tick int
		want float32
	}{
		{0, 282.3743286}, {133, 284.4361877}, {5999, 359.9891663}, {6000, 0}, {11732, 73.4842453},
		{17999, 179.9829254}, {18000, 180}, {18001, 180.0170746}, {22860, 264.2012329}, {23999, 282.3587952},
	} {
		if got := environmentSkyAngle(tc.tick); got != tc.want {
			t.Errorf("at %d got %.9g want %.9g", tc.tick, got, tc.want)
		}
	}
	last := float32(-1)
	for i := range 24000 {
		angle := environmentSkyAngle((i + 6000) % 24000)
		if !(angle > last && angle < 360) {
			t.Fatalf("non-increasing angle at tick %d past noon: %g after %g", i, angle, last)
		}
		last = angle
	}
}
