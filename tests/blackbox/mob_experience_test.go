//go:build blackbox

package blackbox

import (
	"fmt"
	"maps"
	"testing"
)

// Compare each value update with the corresponding unit of experience.
// A merged unit increases Count without another spawn or a larger Value.
type mobRewardCase struct {
	kind, nbt string
	min, max  int
}

func compareMobExperience(t *testing.T, actor string, samples []mobRewardCase) {
	t.Helper()
	runMobAirProbe(t, actor, func(p *mobAirProbe) {
		t := p.t
		movingBorderReply(t, p.command("gamemode survival"), "commands.gamemode.success.self")
		movingBorderReply(t, p.command("random reset * -17 false false"), "commands.random.reset.all.success")
		for i, sample := range samples {
			w := checkMobReward(p, i, sample)
			w.clear(p)
		}
	})
}

func checkMobReward(p *mobAirProbe, i int, sample mobRewardCase) *lootWitness {
	t := p.t
	t.Helper()
	label := fmt.Sprintf("%s-%d", sample.kind, i)
	var orbs []experienceStack
	w := observeLootDeathBeforeSteps(p, i+1, sample.kind, sample.nbt, 0, "1000 minecraft:player_attack by @s", func(w *lootWitness) {
		orbs = queryMobOrbs(p, label, w.observe)
	})
	total := 0
	units, entities, wire := map[int]int{}, map[int]int{}, map[int]int{}
	for _, o := range orbs {
		if o.age != 0 {
			t.Fatalf("%s expected a fresh reward, got %+v", label, o)
		}
		total += o.value * o.count
		units[o.value] += o.count
		entities[o.value]++
	}
	for i, v := range w.values {
		if v <= 0 || i > 0 && w.values[i-1] < v {
			t.Fatalf("%s invalid value metadata or spawn order %v", label, w.values)
		}
		wire[int(v)]++
	}
	t.Logf("%s %d XP from %v, metadata %v", label, total, orbs, w.values)
	if !maps.Equal(entities, wire) || total < sample.min || total > sample.max {
		t.Fatalf("%s got %d XP, NBT %+v, packets %v, want %d..%d", label, total, orbs, w.values, sample.min, sample.max)
	}
	// All samples are below 73. Count units before comparing the split.
	want := map[int]int{}
	for _, v := range []int{37, 17, 7, 3, 1} {
		if total >= v {
			want[v] = total / v
			total %= v
		}
	}
	if !maps.Equal(units, want) {
		t.Fatalf("%s denomination counts %v want %v", label, units, want)
	}

	return w
}

func TestMobExperienceSlotsParity(t *testing.T) {
	runMobAirProbe(t, "RewardSlots", func(p *mobAirProbe) {
		t := p.t
		movingBorderReply(t, p.command("gamemode survival"), "commands.gamemode.success.self")
		serial := 0
		for _, slot := range []string{"body", "saddle"} {
			for chance := range 3 {
				nbt := fmt.Sprintf(`,equipment:{%s:{id:"minecraft:leather",count:1}},drop_chances:{%s:%d.0f}`, slot, slot, chance)
				sample := mobRewardCase{"skeleton", nbt, 5, 5}
				var dropped int32 = 1
				if chance == 0 {
					dropped = 0
					if slot == "body" {
						sample.min, sample.max = 6, 8
					}
				}
				w := checkMobReward(p, serial, sample)
				if w.items["leather"] != dropped {
					t.Fatalf("%s chance %d yielded %v, want %d leather", slot, chance, w.items, dropped)
				}
				w.clear(p)
				serial++
			}
		}
	})
}

func TestMobExperienceCommonParity(t *testing.T) {
	compareMobExperience(t, "RewardCommon", []mobRewardCase{
		{"pig", "", 1, 3},
		{"cow", "", 1, 3},
		{"chicken", "", 1, 3},
		{"sheep", "", 1, 3},
		{"zombie", "", 5, 5},
		{"skeleton", "", 5, 5},
		{"creeper", "", 5, 5},
		{"slime", `,Size:0`, 1, 1},
		{"spider", "", 5, 5},
		{"cave_spider", "", 5, 5},
		{"drowned", "", 5, 5},
		{"husk", "", 5, 5},
		{"stray", "", 5, 5},
		{"wither_skeleton", "", 5, 5},
		{"enderman", "", 5, 5},
		{"blaze", "", 10, 10},
		{"witch", "", 5, 5},
		{"zombified_piglin", "", 5, 5},
		{"iron_golem", "", 0, 0},
		{"pillager", "", 5, 5},
		{"magma_cube", `,Size:0`, 1, 1},
	})
}

func TestMobExperienceWildlifeParity(t *testing.T) {
	compareMobExperience(t, "RewardWildlife", []mobRewardCase{
		{"bogged", "", 5, 5},
		{"breeze", "", 10, 10},
		{"camel_husk", "", 1, 3},
		{"cat", "", 1, 3},
		{"cod", "", 1, 3},
		{"copper_golem", "", 0, 0},
		{"dolphin", "", 1, 3},
		{"donkey", "", 1, 3},
		{"elder_guardian", "", 10, 10},
		{"evoker", "", 10, 10},
		{"ghast", "", 5, 5},
		{"glow_squid", "", 1, 3},
		{"guardian", "", 10, 10},
		{"hoglin", "", 5, 5},
		{"horse", "", 1, 3},
		{"llama", "", 1, 3},
		{"mooshroom", "", 1, 3},
		{"mule", "", 1, 3},
		{"nautilus", "", 1, 3},
		{"panda", "", 1, 3},
		{"parched", "", 5, 5},
	})
}

func TestMobExperienceAquaticParity(t *testing.T) {
	compareMobExperience(t, "RewardAquatic", []mobRewardCase{
		{"parrot", "", 1, 3},
		{"phantom", "", 5, 5},
		{"polar_bear", "", 1, 3},
		{"pufferfish", "", 1, 3},
		{"rabbit", "", 1, 3},
		{"ravager", "", 20, 20},
		{"salmon", "", 1, 3},
		{"shulker", "", 5, 5},
		{"skeleton_horse", "", 1, 3},
		{"snow_golem", "", 0, 0},
		{"squid", "", 1, 3},
		{"strider", "", 1, 3},
		{"trader_llama", "", 1, 3},
		{"tropical_fish", "", 1, 3},
		{"turtle", "", 1, 3},
		{"vindicator", "", 5, 5},
		{"warden", "", 5, 5},
		{"zoglin", "", 5, 5},
		{"zombie_horse", "", 1, 3},
		{"zombie_nautilus", "", 1, 3},
		{"zombie_villager", "", 5, 5},
	})
}

func TestMobExperienceVillageParity(t *testing.T) {
	compareMobExperience(t, "RewardVillage", []mobRewardCase{
		{"allay", "", 0, 0},
		{"armadillo", "", 1, 3},
		{"axolotl", "", 1, 3},
		{"bat", "", 0, 0},
		{"bee", "", 1, 3},
		{"camel", "", 1, 3},
		{"endermite", "", 3, 3},
		{"fox", "", 1, 3},
		{"frog", "", 1, 3},
		{"giant", "", 5, 5},
		{"goat", "", 1, 3},
		{"happy_ghast", "", 1, 3},
		{"illusioner", "", 5, 5},
		{"ocelot", "", 1, 3},
		{"piglin", "", 5, 5},
		{"piglin_brute", "", 20, 20},
		{"silverfish", "", 5, 5},
		{"sniffer", "", 1, 3},
		{"vex", "", 3, 3},
		{"villager", "", 0, 0},
		{"wandering_trader", "", 0, 0},
		{"wolf", "", 1, 3},
	})
}

func TestMobExperienceYoungParity(t *testing.T) {
	compareMobExperience(t, "RewardYoung", []mobRewardCase{
		{"pig", `,Age:-200`, 0, 0},
		{"cow", `,Age:-200`, 0, 0},
		{"sheep", `,Age:-200`, 0, 0},
		{"chicken", `,Age:-200`, 0, 0},
		{"wolf", `,Age:-200`, 0, 0},
		{"hoglin", `,Age:-200`, 3, 3},
		{"zoglin", `,IsBaby:1b`, 5, 5},
		{"piglin", `,IsBaby:1b`, 5, 5},
		{"zombie", `,IsBaby:1b`, 12, 12},
		{"drowned", `,IsBaby:1b`, 12, 12},
		{"husk", `,IsBaby:1b`, 12, 12},
		{"zombie_villager", `,IsBaby:1b`, 12, 12},
		{"zombified_piglin", `,IsBaby:1b`, 12, 12},
		{"camel_husk", `,Age:-200`, 1, 3},
		{"zombie_horse", `,Age:-200`, 0, 0},
		{"zombie_nautilus", `,Age:-200`, 1, 3},
		{"turtle", `,Age:-200`, 0, 0},
		{"dolphin", `,Age:-200`, 0, 0},
		{"strider", `,Age:-200`, 0, 0},
	})
}

func TestMobExperienceEquipmentParity(t *testing.T) {
	const fourSlots = `,equipment:{head:{id:"minecraft:stone",count:1},feet:{id:"minecraft:stone",count:1},mainhand:{id:"minecraft:stone",count:1},offhand:{id:"minecraft:stone",count:1}},drop_chances:{head:0.0f,feet:0.0f,mainhand:0.0f,offhand:0.0f}`
	compareMobExperience(t, "RewardEquipment", []mobRewardCase{
		{"zombie", fourSlots, 9, 17},
		{"zombie", `,equipment:{mainhand:{id:"minecraft:stone",count:1}},drop_chances:{mainhand:1.0f}`, 5, 5},
		{"zombie", `,equipment:{mainhand:{id:"minecraft:stone",count:1}},drop_chances:{mainhand:2.0f}`, 5, 5},
		{"zombie", ",IsBaby:1b" + fourSlots, 16, 24},
		{"skeleton", `,equipment:{body:{id:"minecraft:stone",count:1},saddle:{id:"minecraft:stone",count:1}},drop_chances:{body:0.0f,saddle:0.0f}`, 6, 8},
		{"skeleton", `,equipment:{body:{id:"minecraft:stone",count:1}},drop_chances:{body:0.0f}`, 6, 8},
		{"skeleton", `,equipment:{saddle:{id:"minecraft:stone",count:1}},drop_chances:{saddle:0.0f}`, 5, 5},
		{"ravager", fourSlots, 24, 32},
		{"elder_guardian", fourSlots, 14, 22},
		{"guardian", fourSlots, 14, 22},
		{"blaze", fourSlots, 14, 22},
		{"breeze", fourSlots, 14, 22},
		{"warden", fourSlots, 9, 17},
		{"creaking", "", 0, 0},
		{"iron_golem", fourSlots, 0, 0},
		{"zoglin", fourSlots, 9, 17},
		{"pig", fourSlots, 1, 3},
		{"cod", fourSlots, 1, 3},
		{"hoglin", fourSlots, 5, 5},
		{"piglin_brute", fourSlots, 24, 32},
		{"piglin", `,equipment:{mainhand:{id:"minecraft:iron_pickaxe",count:1}},drop_chances:{mainhand:0.0f}`, 5, 5},
	})
}

func TestMobExperienceSizeParity(t *testing.T) {
	compareMobExperience(t, "RewardSize", []mobRewardCase{
		{"slime", `,Size:1`, 2, 2},
		{"magma_cube", `,Size:2`, 3, 3},
		{"slime", `,Size:3`, 4, 4},
		{"magma_cube", `,Size:5`, 6, 6},
		{"sulfur_cube", `,Size:1`, 1, 2},
		{"sulfur_cube", `,Age:-300`, 0, 0},
		{"sulfur_cube", `,Age:-300,Size:3,AgeLocked:1b,ForcedAge:52`, 0, 0},
		{"slime", `,Age:-300,Size:0`, 1, 1},
		{"magma_cube", `,Age:-300,Size:1`, 2, 2},
		{"sulfur_cube", `,Size:3`, 1, 2},
		{"tadpole", "", 0, 0},
		{"chicken", `,IsChickenJockey:1b`, 10, 10},
		{"hoglin", `,Age:-9999`, 3, 3},
		{"wither", `,Invul:0`, 50, 50},
		{"chicken", `,IsChickenJockey:1b,Age:-200`, 0, 0},
		{"slime", `,Size:10`, 11, 11},
		{"magma_cube", `,Size:8`, 9, 9},
	})
}
