//go:build blackbox

package blackbox

import (
	"fmt"
	"maps"
	"testing"
)

// Every sample includes the next command draw. Identical drops alone
// cannot distinguish an empty selection from a skipped random call.
type entityLootSample struct {
	kind, extra string
	drops       map[string]int32
	next        int32
}

func checkEntityLoot(p *mobAirProbe, w *lootWitness, want entityLootSample) {
	p.t.Helper()
	if !maps.Equal(w.items, want.drops) {
		p.t.Errorf("%s items %v, want %v", want.kind, w.items, want.drops)
	}
	checkRandomSequenceCommand(p.t, p.client, "random value 0..999999 minecraft:entities/"+want.kind, "commands.random.sample.success", want.next)
	p.t.Logf("entity %s drops=%v orbs=%d next=%d", want.kind, w.items, w.orbs, want.next)
	w.clear(p)
}

func checkLootGroup(p *mobAirProbe, seed int, player bool, samples []entityLootSample) {
	t := p.t
	t.Helper()
	movingBorderReply(t, p.command(fmt.Sprintf("random reset * %d false false", seed)), "commands.random.reset.all.success")
	for i, sample := range samples {
		extra, hits := sample.extra, 0
		if player {
			extra += ",Health:1f"
			hits = 1
		}
		w := observeLootDeath(p, i+1, sample.kind, extra, hits, "")
		if !player && w.orbs != 0 {
			t.Errorf("%s yielded %d experience spawns on /kill", sample.kind, w.orbs)
		}
		checkEntityLoot(p, w, sample)
	}
}

func TestEntityLootCommandParity(t *testing.T) {
	runMobAirProbe(t, "CommandDrops", func(p *mobAirProbe) {
		movingBorderReply(p.t, p.command("gamemode survival"), "commands.gamemode.success.self")
		checkLootGroup(p, -17, false, []entityLootSample{
			{"pig", "", map[string]int32{"porkchop": 1}, 773369},
			{"cow", "", map[string]int32{"beef": 3}, 741471},
			{"chicken", "", map[string]int32{"chicken": 1}, 773369},
			{"sheep", "", map[string]int32{"mutton": 1, "white_wool": 1}, 773369},
			{"zombie", "", nil, 773369},
			{"skeleton", "", map[string]int32{"bone": 2}, 741471},
			{"creeper", "", nil, 773369},
			{"slime", ",Size:0", nil, 773369},
			{"spider", "", nil, 773369},
			{"cave_spider", "", nil, 773369},
			{"drowned", "", nil, 773369},
			{"husk", "", nil, 773369},
			{"stray", "", map[string]int32{"bone": 2}, 741471},
			{"wither_skeleton", "", map[string]int32{"bone": 2}, 741471},
			{"enderman", "", nil, 773369},
			{"blaze", "", nil, 9755},
			{"witch", "", map[string]int32{"redstone": 8, "stick": 2}, 799312},
			{"zombified_piglin", "", map[string]int32{"gold_nugget": 1}, 741471},
			{"iron_golem", "", map[string]int32{"iron_ingot": 5}, 741471},
			{"pillager", "", nil, 9755},
			{"magma_cube", ",Size:0", nil, 9755},
		})
	})
}

func TestEntityLootWildlifeParity(t *testing.T) {
	runMobAirProbe(t, "WildlifeDrops", func(p *mobAirProbe) {
		movingBorderReply(p.t, p.command("gamemode survival"), "commands.gamemode.success.self")
		checkLootGroup(p, -17, false, []entityLootSample{
			{"bogged", "", map[string]int32{"bone": 2}, 741471},
			{"breeze", "", nil, 9755},
			{"camel_husk", "", map[string]int32{"rotten_flesh": 2}, 773369},
			{"cat", "", nil, 773369},
			{"cod", "", map[string]int32{"cod": 1}, 773369},
			{"copper_golem", "", map[string]int32{"copper_ingot": 1}, 773369},
			{"dolphin", "", nil, 773369},
			{"donkey", "", nil, 773369},
			{"elder_guardian", "", map[string]int32{"prismarine_crystals": 1}, 844966},
			{"evoker", "", map[string]int32{"totem_of_undying": 1}, 9755},
			{"ghast", "", map[string]int32{"gunpowder": 2}, 741471},
			{"glow_squid", "", map[string]int32{"glow_ink_sac": 1}, 773369},
			{"guardian", "", map[string]int32{"prismarine_crystals": 1}, 741471},
			{"hoglin", "", map[string]int32{"leather": 1, "porkchop": 2}, 741471},
			{"horse", "", nil, 773369},
			{"llama", "", nil, 773369},
			{"mooshroom", "", map[string]int32{"beef": 3}, 741471},
			{"mule", "", nil, 773369},
			{"nautilus", "", nil, 9755},
			{"panda", "", map[string]int32{"bamboo": 1}, 9755},
			{"parched", "", map[string]int32{"bone": 2}, 741471},
		})
	})
}

func TestEntityLootCreatureParity(t *testing.T) {
	runMobAirProbe(t, "CreatureDrops", func(p *mobAirProbe) {
		movingBorderReply(p.t, p.command("gamemode survival"), "commands.gamemode.success.self")
		checkLootGroup(p, -17, false, []entityLootSample{
			{"parrot", "", map[string]int32{"feather": 1}, 773369},
			{"phantom", "", nil, 9755},
			{"polar_bear", "", map[string]int32{"cod": 2}, 741471},
			{"pufferfish", "", map[string]int32{"pufferfish": 1}, 773369},
			{"rabbit", "", map[string]int32{"rabbit": 1}, 773369},
			{"ravager", "", map[string]int32{"saddle": 1}, 9755},
			{"salmon", "", map[string]int32{"salmon": 1}, 773369},
			{"shulker", "", map[string]int32{"shulker_shell": 1}, 773369},
			{"skeleton_horse", "", nil, 773369},
			{"snow_golem", "", nil, 773369},
			{"squid", "", map[string]int32{"ink_sac": 1}, 773369},
			{"strider", "", map[string]int32{"string": 2}, 773369},
			{"trader_llama", "", nil, 773369},
			{"tropical_fish", "", map[string]int32{"tropical_fish": 1}, 773369},
			{"turtle", "", nil, 773369},
			{"vindicator", "", nil, 9755},
			{"warden", "", map[string]int32{"sculk_catalyst": 1}, 9755},
			{"zoglin", "", map[string]int32{"rotten_flesh": 1}, 773369},
			{"zombie_horse", "", map[string]int32{"rotten_flesh": 2}, 773369},
			{"zombie_nautilus", "", nil, 9755},
			{"zombie_villager", "", nil, 773369},
		})
	})
}

func TestEntityLootingParity(t *testing.T) {
	runMobAirProbe(t, "LootingDrops", func(p *mobAirProbe) {
		movingBorderReply(p.t, p.command("gamemode survival"), "commands.gamemode.success.self")
		prepareLootWeapon(p)("diamond_sword[enchantments={looting:3}]")
		checkLootGroup(p, -17, true, []entityLootSample{
			{"pig", "", map[string]int32{"porkchop": 3}, 741471},
			{"cow", "", map[string]int32{"beef": 3, "leather": 2}, 799312},
			{"chicken", "", map[string]int32{"chicken": 3, "feather": 2}, 844966},
			{"sheep", "", map[string]int32{"mutton": 3, "white_wool": 1}, 741471},
			{"zombie", "", map[string]int32{"rotten_flesh": 2}, 844966},
			{"skeleton", "", map[string]int32{"arrow": 2, "bone": 2}, 799312},
			{"creeper", "", map[string]int32{"gunpowder": 2}, 741471},
			{"slime", ",Size:0", map[string]int32{"slime_ball": 2}, 741471},
			{"spider", "", map[string]int32{"spider_eye": 1, "string": 2}, 799312},
			{"cave_spider", "", map[string]int32{"spider_eye": 1, "string": 2}, 799312},
			{"drowned", "", map[string]int32{"rotten_flesh": 2}, 844966},
			{"husk", "", map[string]int32{"rotten_flesh": 2}, 844966},
			{"stray", "", map[string]int32{"arrow": 2, "bone": 2, "tipped_arrow/slowness": 1}, 412649},
			{"wither_skeleton", "", map[string]int32{"bone": 2, "coal": 2}, 305450},
			{"enderman", "", map[string]int32{"ender_pearl": 2}, 741471},
			{"blaze", "", map[string]int32{"blaze_rod": 2}, 741471},
			{"witch", "", map[string]int32{"redstone": 9, "stick": 2}, 412649},
			{"zombified_piglin", "", map[string]int32{"gold_nugget": 1, "rotten_flesh": 2}, 305450},
			{"iron_golem", "", map[string]int32{"iron_ingot": 5}, 741471},
			{"pillager", "", nil, 9755},
			{"magma_cube", ",Size:0", nil, 9755},
		})
	})
}

func TestEntityLootBonusesParity(t *testing.T) {
	runMobAirProbe(t, "BonusDrops", func(p *mobAirProbe) {
		movingBorderReply(p.t, p.command("gamemode survival"), "commands.gamemode.success.self")
		prepareLootWeapon(p)("diamond_sword[enchantments={looting:3}]")
		checkLootGroup(p, -17, true, []entityLootSample{
			{"bogged", "", map[string]int32{"arrow": 2, "bone": 2, "tipped_arrow/poison": 1}, 412649},
			{"parched", "", map[string]int32{"arrow": 2, "bone": 2, "tipped_arrow/weakness": 1}, 412649},
			{"sheep", ",Color:14b", map[string]int32{"mutton": 3, "red_wool": 1}, 741471},
			{"mooshroom", "", map[string]int32{"beef": 3, "leather": 2}, 799312},
			{"breeze", "", map[string]int32{"breeze_rod": 6}, 741471},
			{"shulker", "", map[string]int32{"shulker_shell": 1}, 773369},
		})
		checkLootGroup(p, 8, true, []entityLootSample{
			{"zombie", "", map[string]int32{"iron_ingot": 1, "rotten_flesh": 3}, 205930},
			{"drowned", "", map[string]int32{"copper_ingot": 1, "rotten_flesh": 3}, 183213},
			{"wither_skeleton", "", map[string]int32{"bone": 4, "coal": 3, "wither_skeleton_skull": 1}, 10294},
			{"zombified_piglin", "", map[string]int32{"gold_ingot": 1, "gold_nugget": 3, "rotten_flesh": 3}, 10294},
			{"husk", "", map[string]int32{"iron_ingot": 1, "rotten_flesh": 3}, 205930},
			{"zombie_villager", "", map[string]int32{"iron_ingot": 1, "rotten_flesh": 3}, 205930},
		})
		checkLootGroup(p, 18, true, []entityLootSample{
			{"cod", "", map[string]int32{"bone_meal": 1, "cod": 1}, 618749},
			{"nautilus", "", map[string]int32{"nautilus_shell": 1}, 618749},
			{"pufferfish", "", map[string]int32{"bone_meal": 1, "pufferfish": 1}, 618749},
			{"salmon", "", map[string]int32{"bone_meal": 1, "salmon": 1}, 618749},
			{"tropical_fish", "", map[string]int32{"bone_meal": 1, "tropical_fish": 1}, 618749},
		})
	})
}

func TestEntitySmeltedLootParity(t *testing.T) {
	runMobAirProbe(t, "SmeltedDrops", func(p *mobAirProbe) {
		movingBorderReply(p.t, p.command("gamemode survival"), "commands.gamemode.success.self")
		prepareLootWeapon(p)("diamond_sword[enchantments={looting:3,fire_aspect:1}]")
		checkLootGroup(p, 10, true, []entityLootSample{
			{"zombie", "", map[string]int32{"baked_potato": 1, "rotten_flesh": 4}, 635556},
			{"husk", "", map[string]int32{"baked_potato": 1, "rotten_flesh": 4}, 635556},
			{"zombie_villager", "", map[string]int32{"baked_potato": 1, "rotten_flesh": 4}, 635556},
			{"pig", "", map[string]int32{"cooked_porkchop": 5}, 703120},
			{"chicken", "", map[string]int32{"cooked_chicken": 1, "feather": 4}, 764796},
			{"cow", "", map[string]int32{"cooked_beef": 5, "leather": 4}, 635556},
			{"rabbit", "", map[string]int32{"cooked_rabbit": 1, "rabbit_hide": 3}, 635556},
			{"cod", "", map[string]int32{"cooked_cod": 1}, 391918},
			{"salmon", "", map[string]int32{"cooked_salmon": 1}, 391918},
		})
		checkLootGroup(p, 130, true, []entityLootSample{
			{"guardian", "", map[string]int32{"cooked_cod": 3, "cooked_salmon": 1, "prismarine_shard": 2}, 14591},
			{"elder_guardian", "", map[string]int32{"cooked_cod": 3, "cooked_salmon": 1, "prismarine_shard": 2, "wet_sponge": 1}, 804566},
		})
	})
}

// The arrow and the returning fireball distinguish an immediate source
// from the responsible attacker. The second ghast is a negative control
// for guessing a reflection from just the damage type and amount.
func TestEntityLootSourceParity(t *testing.T) {
	runMobAirProbe(t, "SourceDrops", func(p *mobAirProbe) {
		t := p.t
		movingBorderReply(t, p.command("gamemode survival"), "commands.gamemode.success.self")
		movingBorderReply(t, p.command("random reset * -17 false false"), "commands.random.reset.all.success")
		movingBorderReply(t, p.command(`summon minecraft:skeleton 5.5 -60 6.5 {Tags:["arrow_skeleton"],NoAI:1b,PersistenceRequired:1b}`), "commands.summon.success")
		movingBorderReply(t, p.command(`summon minecraft:fireball 4.5 -40 5.5 {Tags:["drop_orb"],ExplosionPower:0b}`), "commands.summon.success")
		cases := []struct {
			damage, rejected string
			want             entityLootSample
		}{
			{"1000 minecraft:arrow by @e[tag=arrow_skeleton,limit=1]", "", entityLootSample{"creeper", "", map[string]int32{"music_disc_ward": 1}, 741471}},
			{"1000 minecraft:arrow by @e[tag=arrow_skeleton,limit=1]", "", entityLootSample{"creeper", "", map[string]int32{"gunpowder": 2, "music_disc_ward": 1}, 305450}},
			{"1000 minecraft:arrow by @e[tag=arrow_skeleton,limit=1]", "", entityLootSample{"creeper", "", map[string]int32{"gunpowder": 1, "music_disc_ward": 1}, 953477}},
			{"1000 minecraft:arrow by @e[tag=arrow_skeleton,limit=1]", "", entityLootSample{"creeper", "", map[string]int32{"gunpowder": 1, "music_disc_wait": 1}, 417551}},
			{"1000 minecraft:arrow by @e[tag=arrow_skeleton,limit=1]", "", entityLootSample{"creeper", "", map[string]int32{"gunpowder": 2, "music_disc_wait": 1}, 675124}},
			{"1000 minecraft:arrow by @e[tag=arrow_skeleton,limit=1]", "", entityLootSample{"creeper", "", map[string]int32{"gunpowder": 2, "music_disc_11": 1}, 163742}},
			{"1000 minecraft:arrow by @s", "", entityLootSample{"creeper", "", map[string]int32{"gunpowder": 2}, 396190}},
			{"1000 minecraft:lightning_bolt", "", entityLootSample{"turtle", "", map[string]int32{"bowl": 1}, 773369}},
			{"1000 minecraft:generic", "", entityLootSample{"turtle", "", map[string]int32{"seagrass": 2}, 844966}},
			{"1 minecraft:fireball by @e[tag=drop_orb,limit=1] from @s", "", entityLootSample{"ghast", "", map[string]int32{"gunpowder": 2, "music_disc_tears": 1}, 741471}},
			{"1000 minecraft:generic by @s", "1000 minecraft:fireball by @s", entityLootSample{"ghast", "", map[string]int32{"ghast_tear": 1, "gunpowder": 2}, 305450}},
			{"1 minecraft:generic by @e[tag=drop_orb,limit=1] from @s", "", entityLootSample{"ghast", "", map[string]int32{"gunpowder": 2}, 953477}},
			{"1000 minecraft:generic", "", entityLootSample{"sheep", ",Color:14b", map[string]int32{"mutton": 1, "red_wool": 1}, 773369}},
			{"1000 minecraft:generic", "", entityLootSample{"sheep", ",Color:11b", map[string]int32{"blue_wool": 1, "mutton": 2}, 844966}},
			{"1000 minecraft:generic", "", entityLootSample{"sheep", ",Color:11b,Sheared:1b", map[string]int32{"mutton": 2}, 305450}},
			{"1000 minecraft:player_attack by @s", "", entityLootSample{"pig", ",Age:-200", nil, 9755}},
			{"1000 minecraft:player_attack by @s", "", entityLootSample{"zombie", ",IsBaby:1b", nil, 741471}},
			{"1000 minecraft:player_attack by @s", "", entityLootSample{"zombie", ",IsBaby:1b", map[string]int32{"rotten_flesh": 2}, 305450}},
			{"1000 minecraft:player_attack by @s", "", entityLootSample{"drowned", ",IsBaby:1b", nil, 741471}},
			{"1000 minecraft:player_attack by @s", "", entityLootSample{"zombified_piglin", ",IsBaby:1b", map[string]int32{"gold_nugget": 1}, 844966}},
			{"1000 minecraft:player_attack by @s", "", entityLootSample{"hoglin", ",Age:-200", nil, 9755}},
			{"1000 minecraft:player_attack by @s", "", entityLootSample{"zoglin", ",IsBaby:1b", map[string]int32{"rotten_flesh": 1}, 773369}},
			{"1000 minecraft:player_attack by @s", "", entityLootSample{"piglin", ",IsBaby:1b", nil, 9755}},
			{"1000 minecraft:player_attack by @s", "", entityLootSample{"zombie_villager", ",IsBaby:1b", nil, 741471}},
			{"1000 minecraft:player_attack by @s", "", entityLootSample{"husk", ",IsBaby:1b", nil, 741471}},
		}
		for i, tc := range cases {
			w := observeLootDeath(p, i+1, tc.want.kind, tc.want.extra, 0, tc.damage, tc.rejected)
			checkEntityLoot(p, w, tc.want)
		}
	})
}
