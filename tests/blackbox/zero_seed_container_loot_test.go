//go:build blackbox

package blackbox

import (
	"path/filepath"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

func TestZeroSeedContainerLootParity(t *testing.T) {
	const actor, table = "ZeroLoot", "minecraft:chests/igloo_chest"
	chest := [3]int{8, -60, 8}
	seeded := [3]int{10, -60, 10}
	barrel := [3]int{12, -60, 12}
	seededItems, chestItems := iglooLoot27SlotFixtures()
	barrelItems := map[int8]namedLootStack{
		6: {"rotten_flesh", 1}, 14: {"golden_apple", 1}, 19: {"emerald", 1},
		20: {"gold_nugget", 1}, 26: {"gold_nugget", 1},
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
				`setblock 8 -60 8 minecraft:chest{LootTable:"minecraft:chests/igloo_chest"}`,
				`setblock 10 -60 10 minecraft:chest{LootTable:"minecraft:chests/igloo_chest",LootTableSeed:159357L}`,
				`setblock 12 -60 12 minecraft:barrel{LootTable:"minecraft:chests/igloo_chest",LootTableSeed:0L}`,
			} {
				movingBorderReply(t, capturePlayCommand(t, peer, cmd), "commands.setblock.success")
			}

			readZeroLootSlot(t, peer, "hotbar.0", "10 -60 10 container.0")
			movingBorderReply(t, capturePlayCommand(t, peer, "save-all flush"), "commands.save.success")
			blocks := zeroLootBlockEntities(t, leg.world)
			checkArmedZeroLoot(t, blocks[chest], "minecraft:chest", table)
			checkArmedZeroLoot(t, blocks[barrel], "minecraft:barrel", table)
			checkUnpackedZeroLoot(t, blocks[seeded], "minecraft:chest", seededItems)
			checkNamedLootInventory(t, leg.world, actor, map[int8]namedLootStack{0: {"wheat", 1}})
			checkStream(t, leg.world, -7272307812414862617, -4125032291549151173)

			readZeroLootSlot(t, peer, "hotbar.0", "8 -60 8 container.4")
			readZeroLootSlot(t, peer, "hotbar.1", "8 -60 8 container.3")
			movingBorderReply(t, capturePlayCommand(t, peer, "save-all flush"), "commands.save.success")
			blocks = zeroLootBlockEntities(t, leg.world)
			checkUnpackedZeroLoot(t, blocks[chest], "minecraft:chest", chestItems)
			checkUnpackedZeroLoot(t, blocks[seeded], "minecraft:chest", seededItems)
			checkArmedZeroLoot(t, blocks[barrel], "minecraft:barrel", table)
			checkNamedLootInventory(t, leg.world, actor, map[int8]namedLootStack{0: {"golden_apple", 1}, 1: {"wheat", 2}})
			checkStream(t, leg.world, 710913451339265906, -3607530864580689713)
			cpWorld(t, leg.world, leg.copy)
		})
	}
	if t.Failed() {
		return
	}
	targets.cleanup()

	checkCold := func(t *testing.T, addr, world string) {
		t.Helper()
		peer := openChatTestPeer(t, addr, actor)
		defer peer.Close()
		checkRandomDraw(t, peer, table, 68)
		readZeroLootSlot(t, peer, "hotbar.2", "12 -60 12 container.14")
		movingBorderReply(t, capturePlayCommand(t, peer, "save-all flush"), "commands.save.success")
		blocks := zeroLootBlockEntities(t, world)
		checkUnpackedZeroLoot(t, blocks[chest], "minecraft:chest", chestItems)
		checkUnpackedZeroLoot(t, blocks[seeded], "minecraft:chest", seededItems)
		checkUnpackedZeroLoot(t, blocks[barrel], "minecraft:barrel", barrelItems)
		checkNamedLootInventory(t, world, actor, map[int8]namedLootStack{
			0: {"golden_apple", 1}, 1: {"wheat", 2}, 2: {"golden_apple", 1},
		})
		checkStream(t, world, 4491038769713057007, 766249515673232291)
		checkRandomDraw(t, peer, table, 57)
	}
	t.Run("vanilla-to-go", func(t *testing.T) {
		s, addr, stop := nativeSavePublicServer(t, toGo)
		defer stop()
		s.SetOpLevel(actor, 4)
		checkCold(t, addr, toGo)
	})
	t.Run("go-to-vanilla", func(t *testing.T) {
		port, ok := freePort()
		if !ok {
			t.Fatal("no loopback port for official readback")
		}
		addr, stop := startVanillaInDir(t, blackboxJar(t), port, props, ops, toVanilla)
		defer stop()
		checkCold(t, addr, filepath.Join(toVanilla, "world"))
	})
}

// Both 27-slot consumers use the same igloo table and starting stream state.
func iglooLoot27SlotFixtures() (seeded, zero map[int8]namedLootStack) {
	seededItems := map[int8]namedLootStack{
		0: {"wheat", 1}, 2: {"wheat", 1}, 4: {"wheat", 1}, 5: {"apple", 1},
		8: {"apple", 1}, 9: {"rotten_flesh", 1}, 10: {"gold_nugget", 1}, 12: {"gold_nugget", 1},
		15: {"gold_nugget", 1}, 18: {"wheat", 1}, 21: {"coal", 1}, 22: {"apple", 1},
		23: {"gold_nugget", 2}, 24: {"coal", 1}, 26: {"golden_apple", 1},
	}
	chestItems := map[int8]namedLootStack{
		3: {"wheat", 2}, 4: {"golden_apple", 1}, 7: {"wheat", 1}, 8: {"rotten_flesh", 1},
		13: {"wheat", 1}, 16: {"wheat", 1}, 17: {"wheat", 2}, 19: {"rotten_flesh", 1},
		21: {"wheat", 1}, 23: {"rotten_flesh", 1}, 25: {"coal", 1}, 26: {"coal", 1},
	}
	return seededItems, chestItems
}

func readZeroLootSlot(t *testing.T, peer *conformance.PlayClient, to, from string) {
	t.Helper()
	movingBorderReply(t, capturePlayCommand(t, peer, "item replace entity @s "+to+" from block "+from),
		"commands.item.entity.set.success.single")
}

func checkArmedZeroLoot(t *testing.T, block map[string]any, id, table string) {
	t.Helper()
	if block["id"] != id || block["LootTable"] != table || block["LootTableSeed"] != nil || block["Items"] != nil {
		t.Fatalf("armed zero-seed %s = %#v, want table %s with no materialized items", id, block, table)
	}
}

func checkUnpackedZeroLoot(t *testing.T, block map[string]any, id string, items map[int8]namedLootStack) {
	t.Helper()
	if block["id"] != id || block["LootTable"] != nil || block["LootTableSeed"] != nil {
		t.Fatalf("unpacked %s = %#v, want absent loot fields", id, block)
	}
	checkSavedLootSlots(t, block["Items"], items)
}

func zeroLootBlockEntities(t *testing.T, root string) map[[3]int]map[string]any {
	t.Helper()
	chunk := readSavedChunk(t, filepath.Join(world.DimensionDir(root, "minecraft:overworld"), "region"), 0, 0, -64, 384)
	return savedBlockEntities(chunk.raw)
}
