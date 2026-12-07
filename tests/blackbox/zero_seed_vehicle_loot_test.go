//go:build blackbox

package blackbox

import (
	"path/filepath"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

func TestZeroSeedVehicleLootParity(t *testing.T) {
	const actor, table = "CartLoot", "minecraft:chests/igloo_chest"
	const chestCart, hopperCart = "minecraft:chest_minecart", "minecraft:hopper_minecart"
	seededItems, chestItems := iglooLoot27SlotFixtures()
	hopperItems := map[int8]namedLootStack{
		0: {"rotten_flesh", 1}, 1: {"emerald", 1}, 2: {"gold_nugget", 1},
		3: {"gold_nugget", 1}, 4: {"golden_apple", 1},
	}
	checkStream := func(t *testing.T, world string, lo, hi int64) {
		t.Helper()
		checkRandomSequenceSave(t, world, map[string]any{
			table: map[string]any{"source": []int64{lo, hi}},
		})
	}

	goWorld := filepath.Join(t.TempDir(), "world")
	props := map[string]string{"view-distance": "2", "simulation-distance": "2"}
	ops := map[string]string{"ops.json": opsJSONFor(actor)}
	targets := requireBlackboxFiles(t, props, ops, func(s *server.Server) {
		s.WorldDir = goWorld
		s.SetOpLevel(actor, 4)
	})
	defer targets.cleanup()
	toGo, toVanilla := filepath.Join(t.TempDir(), "world"), t.TempDir()
	savedIDs := map[string]map[string][4]int32{}
	for _, leg := range []struct{ name, addr, world, copy string }{
		{"vanilla", targets.vanilla, filepath.Join(vanillaDirForDebug, "world"), toGo},
		{"mc-go", targets.mcgo, goWorld, filepath.Join(toVanilla, "world")},
	} {
		t.Run(leg.name, func(t *testing.T) {
			peer := openChatTestPeer(t, leg.addr, actor)
			defer peer.Close()
			checkRandomSequenceCommand(t, peer, "random reset * -17 false false", "commands.random.reset.all.success", int32(0))
			checkRandomDraw(t, peer, table, -39)
			for _, cmd := range []string{
				`summon minecraft:chest_minecart 8.5 -59 8.5 {Tags:["loot_zero"],NoGravity:1b,LootTable:"minecraft:chests/igloo_chest"}`,
				`summon minecraft:chest_minecart 10.5 -59 10.5 {Tags:["loot_seeded"],NoGravity:1b,LootTable:"minecraft:chests/igloo_chest",LootTableSeed:159357L}`,
				`summon minecraft:hopper_minecart 12.5 -59 12.5 {Tags:["loot_cold"],NoGravity:1b,Enabled:0b,LootTable:"minecraft:chests/igloo_chest",LootTableSeed:0L}`,
			} {
				movingBorderReply(t, capturePlayCommand(t, peer, cmd), "commands.summon.success")
			}

			readVehicleLootSlot(t, peer, "hotbar.0", "loot_seeded", "container.0")
			movingBorderReply(t, capturePlayCommand(t, peer, "save-all flush"), "commands.save.success")
			carts := readLootVehicles(t, leg.world)
			checkArmedZeroLoot(t, carts["loot_zero"], chestCart, table)
			checkArmedZeroLoot(t, carts["loot_cold"], hopperCart, table)
			checkUnpackedZeroLoot(t, carts["loot_seeded"], chestCart, seededItems)
			checkNamedLootInventory(t, leg.world, actor, map[int8]namedLootStack{0: {"wheat", 1}})
			checkStream(t, leg.world, -7272307812414862617, -4125032291549151173)

			readVehicleLootSlot(t, peer, "hotbar.0", "loot_zero", "container.4")
			readVehicleLootSlot(t, peer, "hotbar.1", "loot_zero", "container.3")
			movingBorderReply(t, capturePlayCommand(t, peer, "save-all flush"), "commands.save.success")
			carts = readLootVehicles(t, leg.world)
			checkUnpackedZeroLoot(t, carts["loot_zero"], chestCart, chestItems)
			checkUnpackedZeroLoot(t, carts["loot_seeded"], chestCart, seededItems)
			checkArmedZeroLoot(t, carts["loot_cold"], hopperCart, table)
			checkNamedLootInventory(t, leg.world, actor, map[int8]namedLootStack{0: {"golden_apple", 1}, 1: {"wheat", 2}})
			checkStream(t, leg.world, 710913451339265906, -3607530864580689713)
			ids := make(map[string][4]int32, len(carts))
			for tag, row := range carts {
				ids[tag] = lootVehicleUUID(t, row)
			}
			savedIDs[leg.name] = ids
			cpWorld(t, leg.world, leg.copy)
		})
	}
	if t.Failed() {
		return
	}
	targets.cleanup()

	checkCold := func(t *testing.T, addr, world, source string) {
		t.Helper()
		peer := openChatTestPeer(t, addr, actor)
		defer peer.Close()
		checkRandomDraw(t, peer, table, 68)
		readVehicleLootSlot(t, peer, "hotbar.2", "loot_cold", "container.0")
		movingBorderReply(t, capturePlayCommand(t, peer, "save-all flush"), "commands.save.success")
		carts := readLootVehicles(t, world)
		checkUnpackedZeroLoot(t, carts["loot_zero"], chestCart, chestItems)
		checkUnpackedZeroLoot(t, carts["loot_seeded"], chestCart, seededItems)
		checkUnpackedZeroLoot(t, carts["loot_cold"], hopperCart, hopperItems)
		for tag, row := range carts {
			if id := lootVehicleUUID(t, row); id != savedIDs[source][tag] {
				t.Fatalf("%s UUID changed across handoff: %v", tag, id)
			}
		}
		checkNamedLootInventory(t, world, actor, map[int8]namedLootStack{
			0: {"golden_apple", 1}, 1: {"wheat", 2}, 2: {"rotten_flesh", 1},
		})
		checkStream(t, world, 3365494384159199461, 5313581317551640437)
		checkRandomDraw(t, peer, table, 12)
	}
	t.Run("vanilla-to-go", func(t *testing.T) {
		s, addr, stop := nativeSavePublicServer(t, toGo)
		defer stop()
		s.SetOpLevel(actor, 4)
		checkCold(t, addr, toGo, "vanilla")
	})
	t.Run("go-to-vanilla", func(t *testing.T) {
		port, ok := freePort()
		if !ok {
			t.Fatal("no loopback port for official readback")
		}
		addr, stop := startVanillaInDir(t, blackboxJar(t), port, props, ops, toVanilla)
		defer stop()
		checkCold(t, addr, filepath.Join(toVanilla, "world"), "mc-go")
	})
}

func readVehicleLootSlot(t *testing.T, peer *conformance.PlayClient, to, tag, from string) {
	t.Helper()
	command := "item replace entity @s " + to + " from entity @e[tag=" + tag + ",limit=1] " + from
	movingBorderReply(t, capturePlayCommand(t, peer, command), "commands.item.entity.set.success.single")
}

func lootVehicleUUID(t *testing.T, row map[string]any) [4]int32 {
	t.Helper()
	uuid, ok := row["UUID"].([]int32)
	if !ok || len(uuid) != 4 {
		t.Fatalf("invalid saved vehicle UUID %#v", row["UUID"])
	}
	return [4]int32(uuid)
}

func readLootVehicles(t *testing.T, root string) map[string]map[string]any {
	t.Helper()
	rows, err := world.LoadEntityRegions(world.DimensionDir(root, "minecraft:overworld"))
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]map[string]any{}
	for _, e := range rows {
		tags, _ := e["Tags"].(nbt.List)
		for _, tag := range tags.Items {
			switch tag {
			case "loot_zero", "loot_seeded", "loot_cold":
				key := tag.(string)
				if _, duplicate := out[key]; duplicate {
					t.Fatalf("duplicate saved loot vehicle %s", key)
				}
				out[key] = e
			}
		}
	}
	if len(out) != 3 {
		t.Fatalf("saved loot vehicles = %v, want all three tagged vehicles", out)
	}
	return out
}
