//go:build blackbox

package blackbox

import (
	"fmt"
	"testing"
)

// The two item replies expose different parts of the same value. The
// shifted sum keeps a whole number inside a 64-item stack. Wear on a
// 2^24-use tool retains the fractional part, including float rounding.
type itemEnvSample struct {
	tick       int
	scope, key string
	offset     int
}

func addItemEnvCases(cases *[]itemEnvSample, tick int, scope string, keys []string, offsets ...int) {
	if len(keys) != len(offsets) {
		panic("missing environment sample offset")
	}
	for i, key := range keys {
		*cases = append(*cases, itemEnvSample{tick, scope, key, offsets[i]})
	}
}

func runItemEnvSamples(t *testing.T, actor string, cases []itemEnvSample, weather bool, digest string) {
	t.Helper()
	var reference []string
	run := runEntityReach
	if weather {
		run = runInitiallyFrozen
	}
	run(t, actor, func(m *entityReachProbe) {
		m.command("weather clear")
		var rows []string
		stage, last := "", -1
		for i, tc := range cases {
			prefix := ""
			if !weather {
				prefix = "execute in minecraft:" + tc.scope + " run "
			} else if stage != tc.scope {
				stage = tc.scope
				switch stage {
				case "pale", "swamp", "clear":
					biome := map[string]string{"pale": "pale_garden", "swamp": "swamp", "clear": "plains"}[stage]
					movingBorderReply(m.t, m.command("fillbiome -4 -64 -4 4 -56 4 minecraft:"+biome), "commands.fillbiome.success.count")
				default:
					movingBorderReply(m.t, m.command("weather "+stage+" 9999"), "commands.weather.set."+stage)
					// Wait through the weather transition using actual server
					// ticks, then reset the world clock before the reading.
					m.step(m.age(), 102)
				}
				last = -1
			}
			if last != tc.tick {
				movingBorderReply(m.t, m.command(fmt.Sprintf("time set %d", tc.tick)), "commands.time.set.absolute")
				last = tc.tick
			}
			row := itemEnvReply(m, prefix, tc.key, tc.offset)
			if reference != nil && reference[i] != row {
				m.t.Fatalf("%s at %d in %s\nvanilla %s\nmc-go %s", tc.key, tc.tick, tc.scope, reference[i], row)
			}
			rows = append(rows, row)
		}
		checkHiveRows(m.t, actor, rows, digest)
		if reference == nil {
			reference = rows
		}
	})
}

func itemEnvReply(m *entityReachProbe, prefix, key string, offset int) string {
	const slot = "entity @s weapon.mainhand"
	const success = "commands.item.entity.set.success.single"
	start := prefix + "item modify " + slot + " "
	provider := fmt.Sprintf("{type:'environment_attribute',attribute:'%s'}", key)
	movingBorderReply(m.t, m.command("item replace "+slot+" with stone 7"), success)
	count := movingBorderReply(m.t, m.command(start+fmt.Sprintf("{function:'set_count',count:{type:'sum',summands:[%s,%d]}}", provider, 32-offset)), success)
	movingBorderReply(m.t, m.command("item replace "+slot+" with iron_sword[max_damage=16777216,damage=1]"), success)
	tool := movingBorderReply(m.t, m.command(start+fmt.Sprintf("{function:'set_damage',damage:{type:'sum',summands:[%s,%d]}}", provider, -offset)), success)
	return fmt.Sprintf("%v | %v", count[len(count)-1], tool[len(tool)-1])

}

func TestItemWeatherTransitionParity(t *testing.T) {
	var reference []string
	runInitiallyFrozen(t, "SkyDrift", func(m *entityReachProbe) {
		m.command("weather clear")
		var rows []string
		for _, stage := range []string{"rain", "thunder", "clear", "thunder"} {
			movingBorderReply(m.t, m.command("weather "+stage+" 9999"), "commands.weather.set."+stage)
			// Pin both the overlap and the last two increments. A series of
			// float32 additions of 0.01 still falls short of 1 after 100 steps.
			for _, step := range []int{1, 19, 30, 27, 23, 2} {
				m.step(m.age(), step)
				for _, tc := range []struct {
					tick int
					key  string
				}{
					{6000, "gameplay/sky_light_level"},
					{6000, "visual/sky_light_factor"},
					{13000, "visual/sky_light_factor"},
					{13000, "visual/star_brightness"},
					{18000, "visual/star_brightness"},
				} {
					movingBorderReply(m.t, m.command(fmt.Sprintf("time set %d", tc.tick)), "commands.time.set.absolute")
					row := itemEnvReply(m, "", tc.key, 0)
					i := len(rows)
					if reference != nil && reference[i] != row {
						m.t.Fatalf("%s sample %d at %d in %s\nvanilla %s\nmc-go %s", tc.key, i, tc.tick, stage, reference[i], row)
					}
					rows = append(rows, row)
				}
			}
		}
		checkHiveRows(m.t, "weather transitions", rows, "2fda9d2180df9c7b7ac0383b4fd74492511ce78ea26569cadfc8379d3df5b8ca")
		if reference == nil {
			reference = rows
		}
	})
}

func TestItemDimensionNumbersParity(t *testing.T) {
	var cases []itemEnvSample
	dimensions := []string{
		"audio/music_volume",
		"gameplay/cat_waking_up_gift_chance",
		"gameplay/sky_light_level",
		"gameplay/surface_slime_spawn_chance",
		"gameplay/turtle_egg_hatch_chance",
		"visual/cloud_fog_end_distance",
		"visual/cloud_height",
		"visual/fog_end_distance",
		"visual/fog_start_distance",
		"visual/moon_angle",
		"visual/sky_fog_end_distance",
		"visual/sky_light_factor",
		"visual/star_angle",
		"visual/star_brightness",
		"visual/sun_angle",
		"visual/water_fog_end_distance",
		"visual/water_fog_start_distance",
	}
	dayAndMoon := []string{
		"gameplay/cat_waking_up_gift_chance",
		"gameplay/sky_light_level",
		"gameplay/surface_slime_spawn_chance",
		"gameplay/turtle_egg_hatch_chance",
		"visual/sky_light_factor",
		"visual/star_brightness",
	}
	addItemEnvCases(&cases, 6000, "overworld", dimensions, 0, 0, 15, 0, 0, 2048, 192, 1024, 0, 180, 512, 0, 0, 0, 0, 96, -8)
	addItemEnvCases(&cases, 6000, "the_nether", dimensions, 0, 0, 4, 0, 0, 2048, 192, 96, 10, 180, 512, 0, 0, 0, 0, 96, -8)
	addItemEnvCases(&cases, 6000, "the_end", dimensions, 0, 0, 15, 0, 0, 2048, 192, 1024, 0, 180, 512, 0, 0, 0, 0, 96, -8)
	for _, tc := range [][2]int{
		{0, 15}, {13000, 8}, {18000, 4}, {23999, 15}, {24600, 15}, {48000, 15}, {96000, 15},
	} {
		tick := tc[0]
		addItemEnvCases(&cases, tick, "overworld", dayAndMoon, 0, tc[1], 0, 0, 0, 0)
	}
	runItemEnvSamples(t, "EnvSources", cases, false, "f75bc91c1939fa6907cf8305062f2f8d84bc2f2bc12dd203daec60d211b5e142")
}

func TestItemAngleNumbersParity(t *testing.T) {
	var cases []itemEnvSample
	angles := []string{"visual/sun_angle", "visual/moon_angle", "visual/star_angle"}
	// Subtract a whole-degree offset so a fractional change remains
	// visible in wear. The moon leads the sun by half a revolution.
	for _, sample := range []struct{ tick, offset int }{
		{0, 282}, {1, 282}, {92, 283}, {133, 284}, {361, 287}, {362, 287},
		{627, 291}, {730, 293}, {1000, 297}, {2222, 314}, {4199, 340}, {5999, 359},
		{6000, 0}, {6001, 0}, {7025, 10}, {8900, 33}, {11270, 66}, {11732, 73},
		{11959, 76}, {12000, 77}, {12399, 83}, {13000, 93}, {13670, 104}, {15315, 132},
		{17999, 179}, {18000, 180}, {18001, 180}, {21062, 233}, {21905, 248}, {22860, 264},
		{23999, 282}, {24000, 282}, {28333, 341}, {54009, 0},
	} {
		addItemEnvCases(&cases, sample.tick, "overworld", angles, sample.offset, sample.offset+180, sample.offset)
	}
	runItemEnvSamples(t, "SkyMeasure", cases, false, "be975c8c086e6a765dbb0915b98afe29d6df9e461e3068dd766810a2e794a67c")
}

func TestItemTimelineNumbersParity(t *testing.T) {
	var cases []itemEnvSample
	light := []string{
		"gameplay/sky_light_level",
		"visual/sky_light_factor",
		"visual/star_brightness",
	}
	for _, tc := range [][2]int{
		{0, 14}, {91, 14}, {92, 14}, {132, 14}, {133, 15}, {134, 15},
	} {
		tick := tc[0]
		addItemEnvCases(&cases, tick, "overworld", light, tc[1], 0, 0)
	}
	for _, tick := range []int{360, 361, 362, 363} {
		cases = append(cases, itemEnvSample{tick, "overworld", "gameplay/cat_waking_up_gift_chance", 0})
	}
	for _, tc := range [][2]int{
		{627, 15}, {729, 15}, {730, 15}, {731, 15}, {11270, 15}, {11271, 15}, {11373, 15}, {11732, 15}, {11867, 15}, {11868, 14}, {11959, 14}, {12000, 14}, {12399, 11}, {12729, 9}, {13228, 6}, {13139, 7}, {13140, 7}, {13669, 4}, {13670, 4}, {13671, 4}, {17800, 4},
	} {
		tick := tc[0]
		addItemEnvCases(&cases, tick, "overworld", light, tc[1], 0, 0)
	}
	for _, tick := range []int{21061, 21062, 21063, 21904, 21905, 21906} {
		cases = append(cases, itemEnvSample{tick, "overworld", "gameplay/turtle_egg_hatch_chance", 0})
	}
	for _, tc := range [][2]int{
		{22329, 4}, {22330, 4}, {22331, 4}, {22772, 6}, {22860, 7}, {22861, 7}, {23032, 8}, {23356, 10},
	} {
		tick := tc[0]
		addItemEnvCases(&cases, tick, "overworld", light, tc[1], 0, 0)
	}
	for _, tick := range []int{23666, 23667, 23668} {
		cases = append(cases, itemEnvSample{tick, "overworld", "gameplay/cat_waking_up_gift_chance", 0})
	}
	cases = append(cases, itemEnvSample{23758, "overworld", light[0], 12})
	cases = append(cases, itemEnvSample{23758, "overworld", light[1], 0})
	cases = append(cases, itemEnvSample{23758, "overworld", light[2], 0})
	for _, tick := range []int{23999, 24000, 72000, 96000, 120000, 144000, 168000, 192000} {
		cases = append(cases, itemEnvSample{tick, "overworld", "gameplay/surface_slime_spawn_chance", 0})
	}
	runItemEnvSamples(t, "ClockValue", cases, false, "5aba10ab6edbde7483bce22d466cbfee9233f076fae1003e3f6220561a3ea980")
}

func TestItemWeatherNumbersParity(t *testing.T) {
	var cases []itemEnvSample
	weatherKeys := []string{
		"audio/music_volume",
		"gameplay/sky_light_level",
		"visual/cloud_fog_end_distance",
		"visual/fog_end_distance",
		"visual/fog_start_distance",
		"visual/sky_fog_end_distance",
		"visual/sky_light_factor",
		"visual/star_brightness",
		"visual/water_fog_end_distance",
		"visual/water_fog_start_distance",
	}
	cases = append(cases, itemEnvSample{6000, "pale", "audio/music_volume", 0})
	cases = append(cases, itemEnvSample{6000, "swamp", "visual/water_fog_end_distance", 81})
	cases = append(cases, itemEnvSample{6000, "swamp", "visual/water_fog_start_distance", -8})
	addItemEnvCases(&cases, 6000, "clear", weatherKeys, 0, 15, 2048, 1024, 0, 512, 0, 0, 96, -8)
	for _, tc := range [][2]int{
		{6000, 11}, {18000, 4},
	} {
		tick := tc[0]
		addItemEnvCases(&cases, tick, "rain", weatherKeys, 0, tc[1], 2048, 1024, 0, 512, 0, 0, 96, -8)
	}
	for _, tc := range [][2]int{
		{6000, 9}, {18000, 4},
	} {
		tick := tc[0]
		addItemEnvCases(&cases, tick, "thunder", weatherKeys, 0, tc[1], 2048, 1024, 0, 512, 0, 0, 96, -8)
	}
	runItemEnvSamples(t, "SkyWeather", cases, true, "417286913e0c1de410a6f5496cbe4cf33f360383383b8e1bfc3b97fed1ba898d")
}

func TestItemEnvironmentRegistryParity(t *testing.T) {
	var cases []countCase

	// The numeric subset of the 48 registered environment attributes.
	for _, value := range []string{
		`audio/ambient_sounds`, `audio/background_music`, `audio/firefly_bush_sounds`,
		`audio/music_volume`, `gameplay/baby_villager_activity`, `gameplay/bed_rule`,
		`gameplay/bees_stay_in_hive`, `gameplay/can_pillager_patrol_spawn`, `gameplay/can_start_raid`,
		`gameplay/cat_waking_up_gift_chance`, `gameplay/creaking_active`, `gameplay/eyeblossom_open`,
		`gameplay/fast_lava`, `gameplay/increased_fire_burnout`, `gameplay/monsters_burn`,
		`gameplay/nether_portal_spawns_piglin`, `gameplay/piglins_zombify`,
		`gameplay/respawn_anchor_works`, `gameplay/sky_light_level`, `gameplay/snow_golem_melts`,
		`gameplay/surface_slime_spawn_chance`, `gameplay/turtle_egg_hatch_chance`,
		`gameplay/villager_activity`, `gameplay/water_evaporates`, `visual/ambient_light_color`,
		`visual/ambient_particles`, `visual/block_light_tint`, `visual/cloud_color`,
		`visual/cloud_fog_end_distance`, `visual/cloud_height`, `visual/default_dripstone_particle`,
		`visual/fog_color`, `visual/fog_end_distance`, `visual/fog_start_distance`,
		`visual/moon_angle`, `visual/moon_phase`, `visual/night_vision_color`, `visual/sky_color`,
		`visual/sky_fog_end_distance`, `visual/sky_light_color`, `visual/sky_light_factor`,
		`visual/star_angle`, `visual/star_brightness`, `visual/sun_angle`,
		`visual/sunrise_sunset_color`, `visual/water_fog_color`, `visual/water_fog_end_distance`,
		`visual/water_fog_start_distance`,
	} {
		cases = append(cases, countCase{`stone 7`, fmt.Sprintf(`{function:'set_count',count:{type:'environment_attribute',attribute:'%s'}}`, value)})
	}
	runCountModifiers(t, "AttrProbe", cases, "a641cdfcc78eff9fb44cc9d2d6d63a09f83cb79c50060da6e3b9e58a52e37436", func(m *entityReachProbe) {
		movingBorderReply(m.t, m.command("time set 6000"), "commands.time.set.absolute")
		m.command("weather clear")
	})
}

func TestItemAdditionalNumberParity(t *testing.T) {
	var cases []countCase

	// Amount and attribute diagnostics.
	for _, value := range []string{
		`{type:'enchantment_level',amount:3}`, `{type:'enchantment_level',amount:0}`,
		`{type:'enchantment_level',amount:'bad'}`,
		`{type:'enchantment_level',amount:{type:'linear',base:1,per_level_above_first:2}}`,
		`{type:'enchantment_level',amount:{}}`, `{type:'environment_attribute',attribute:1}`,
		`{type:'environment_attribute',attribute:'gameplay/sky_light_level'}`,
		`{type:'environment_attribute',attribute:'gameplay/monsters_burn'}`,
		`{type:'environment_attribute',attribute:'invalid'}`,
		`{type:'environment_attribute',attribute:'visual/fog_color'}`,
		`{type:'environment_attribute',attribute:'gameplay/cat_waking_up_gift_chance'}`,
		`{type:'environment_attribute',attribute:'gameplay/bees_stay_in_hive'}`,
	} {
		cases = append(cases, countCase{`stone 7`, fmt.Sprintf(`{function:'set_count',count:%s}`, value)})
	}

	// Numeric paths and nested inputs.
	for _, value := range []string{
		`{type:'storage',storage:'demo:stuff',path:'m'}`,
		`{type:'storage',storage:'demo:stuff',path:'wide'}`,
		`{type:'storage',storage:'demo:stuff',path:'huge'}`,
		`{type:'storage',storage:'demo:stuff',path:'nested.v'}`,
		`{type:'storage',storage:'demo:stuff',path:'float'}`,
		`{type:'storage',storage:'demo:stuff',path:'frac'}`,
		`{type:'storage',storage:'demo:stuff',path:'zero'}`,
		`{type:'storage',storage:'demo:stuff',path:'list[]'}`,
		`{type:'storage',storage:'demo:stuff',path:'n '}`,
		`{type:'storage',storage:'demo:stuff',path:'n {...}'}`,
		`{type:'storage',storage:'demo:stuff',path:'x..y'}`,
		`{type:'storage',storage:'demo:stuff',path:'n{v:1}'}`,
		`{type:'storage',storage:'demo:stuff',path:'list[+1]'}`,
		`{type:'storage',storage:'demo:stuff',path:'list[2].'}`,
		`{type:'storage',storage:'demo:stuff',path:'longkeyname[xx]'}`,
		`{type:'storage',storage:'demo:stuff',path:'nested{v:14s}.v'}`,
		`{type:'storage',storage:'demo:stuff',path:'nested{v:14}.v'}`,
		`{type:'storage',storage:'demo:stuff',path:'list[1]'}`,
		`{type:'score',target:'this',score:'modvalue',scale:'bad',min:5,max:5}`,
		`{type:'sum',summands:['bad'],min:5,max:5}`,
		`{type:'storage',storage:'demo:stuff',path:'[',min:5,max:5}`,
		`{type:'score',score:'modvalue',target:'direct_attacking_entity'}`,
		`{type:'score',score:'modvalue',target:'interacting_player'}`,
		`{type:'score',score:'modvalue',target:'last_damage_player'}`,
		`{type:'storage',storage:'BAD',path:'list[*]'}`,
		`{type:'storage',storage:'demo:stuff',path:'a[*]'}`,
		`{type:'score',score:'modvalue',target:'this',scale:0.4999999}`,
		`{type:'sum',summands:[1.5,-0.50000006]}`,
	} {
		cases = append(cases, countCase{`stone 7`, fmt.Sprintf(`{function:'set_count',count:%s}`, value)})
	}

	// Sequences and conditions.
	for _, value := range []string{
		`{function:'sequence',functions:[{function:'unknown'},{function:'bad'}]}`,
		`{function:'sequence',functions:[{function:'sequence'}]}`,
		`{function:'sequence',functions:[{function:'set_count',count:3,conditions:[{condition:'bad'}]}]}`,
		`{function:'UNKNOWN'}`, `{function:'bad:bogus'}`, `[{function:'bogus'}]`,
		`{function:'set_count',count:2,conditions:[[]]}`,
		`{function:'set_count',count:2,conditions:[[{condition:'survives_explosion'},{condition:'killed_by_player'}]]}`,
		`{function:'set_count',count:2,conditions:[{condition:'inverted',term:[]}]}`,
		`{function:'set_count',count:2,conditions:[{condition:'all_of',terms:3}]}`,
		`{function:'set_count',count:2,conditions:[{condition:'any_of',terms:['bad','foo']}]}`,
		`{function:'set_count',count:2,conditions:[{condition:'bad'},{condition:'other'}]}`,
		`{function:'set_count',count:2,conditions:[{condition:'inverted',term:{condition:'any_of',terms:[1]}}]}`,
		`{function:'set_count',count:{type:'score',score:'modvalue',target:'this',scale:0.5},conditions:[{condition:'random_chance',chance:{type:'score',target:'this',score:'modvalue'}}]}`,
	} {
		cases = append(cases, countCase{`stone 7`, value})
	}
	runCountModifiers(t, "BroaderMath", cases, "04661d0d1ee25d6ccd84265e0c5684e6425dffcd4a32b52b898baeb03a9e2a3d", func(m *entityReachProbe) {
		installNumberSources(m)
		movingBorderReply(m.t, m.command("time set 133"), "commands.time.set.absolute")
		m.command("data merge storage demo:stuff {wide:4294967301L,huge:9e20d,float:6.9f,frac:1.8d,zero:0}")
	})
}

func TestItemSkyRoundingParity(t *testing.T) {
	var reference []string
	runEntityReach(t, "ClockCount", func(m *entityReachProbe) {
		m.command("weather clear")
		var rows []string
		for _, tick := range []int{
			0, 1, 32, 50, 51, 52, 53, 54, 55, 56, 57, 100, 132, 133, 134, 361, 362, 11866, 11867, 12000, 13000, 13669, 13670, 22861, 23666, 23667, 23999,
		} {
			movingBorderReply(m.t, m.command(fmt.Sprintf("time set %d", tick)), "commands.time.set.absolute")
			for _, key := range []string{"gameplay/sky_light_level", "gameplay/cat_waking_up_gift_chance"} {
				m.command("clear @s")
				movingBorderReply(m.t, m.command("item replace entity @s weapon.mainhand with stone 7"), "commands.item.entity.set.success.single")
				cmd := "item modify entity @s weapon.mainhand {function:'set_count',count:{type:'environment_attribute',attribute:'" + key + "'}}"
				i := len(rows)
				row := hiveItemReply(m, i, cmd)
				if reference != nil && row != reference[i] {
					m.t.Fatalf("%s at %d\nvanilla %s\nmc-go %s", key, tick, reference[i], row)
				}
				rows = append(rows, row)
			}
		}
		checkHiveRows(m.t, "sky rounding", rows, "d184880c03a17f61b5d337a40161f22ad03a02a28a34c1cc2a887c1b7120831e")
		if reference == nil {
			reference = rows
		}
	})
}

func TestItemOtherSkiesParity(t *testing.T) {
	// Near 21062 the sun angle just passes 234 degrees. Move the
	// offsets by one degree to keep the wear reading inside its range.
	cases := []itemEnvSample{
		{0, "the_nether", "visual/moon_angle", 0},
		{0, "the_end", "visual/moon_angle", 0},
		{23999, "overworld", "gameplay/sky_light_level", 14},
		{21062, "overworld", "visual/sun_angle", 234},
		{21062, "overworld", "visual/moon_angle", 414},
		{21062, "overworld", "visual/star_angle", 234},
	}
	keys := []string{"visual/moon_angle", "visual/sun_angle", "visual/sky_light_factor", "gameplay/sky_light_level", "gameplay/surface_slime_spawn_chance", "gameplay/cat_waking_up_gift_chance"}
	for _, tick := range []int{1, 721, 7344, 12991, 23137, 49709} {
		addItemEnvCases(&cases, tick, "the_nether", keys, 0, 0, 0, 4, 0, 0)
		addItemEnvCases(&cases, tick, "the_end", keys, 0, 0, 0, 15, 0, 0)
	}
	runItemEnvSamples(t, "OtherSky", cases, false, "293aad212293ff43d82e8638d3d95a8386df51412043404221d7440ca472b837")
}

func TestItemBiomeNumbersParity(t *testing.T) {
	var reference []string
	runEntityReach(t, "SkyCells", func(m *entityReachProbe) {
		// A single quart cell distinguishes the command source from the
		// slot owner and the cell lookup from the zoomed spawn biome.
		var positions []string
		for z := -1; z <= 5; z++ {
			for x := -1; x <= 5; x++ {
				positions = append(positions, fmt.Sprintf("%d -58 %d", x, z))
			}
		}
		for _, y := range []int{-64, -62, -61, -60, -59, -57, -56, -55, -54} {
			positions = append(positions, fmt.Sprintf("2 %d 2", y))
		}
		positions = append(positions, "0.1 -58 0.1", "0.9 -58 0.9", "-0.1 -58 -0.1", "3.99 -58 3.99")
		var rows []string
		for _, tc := range []struct {
			biome, key string
			offset     int
		}{
			{"pale_garden", "audio/music_volume", 0},
			{"swamp", "visual/water_fog_end_distance", 81},
			{"mangrove_swamp", "visual/water_fog_end_distance", 81},
		} {
			movingBorderReply(m.t, m.command("fillbiome 0 -60 0 0 -60 0 minecraft:"+tc.biome), "commands.fillbiome.success.count")
			for _, pos := range positions {
				row := itemEnvReply(m, "execute positioned "+pos+" run ", tc.key, tc.offset)
				i := len(rows)
				if reference != nil && reference[i] != row {
					m.t.Fatalf("%s at %s in %s\nvanilla %s\nmc-go %s", tc.key, pos, tc.biome, reference[i], row)
				}
				rows = append(rows, row)
			}
		}
		checkHiveRows(m.t, "environment cell", rows, "e865d4499a70b7f5792b4675da809b691c0170efe72352a816adc69d6125fd10")
		if reference == nil {
			reference = rows
		}
	})
}
