//go:build blackbox

package blackbox

import (
	"path/filepath"
	"reflect"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/server"
)

func TestNamedLootNativeSaveParity(t *testing.T) {
	const actor = "NamedLoot"
	const igloo = "minecraft:chests/igloo_chest"
	const fish = "minecraft:gameplay/fishing/fish"
	goWorld := filepath.Join(t.TempDir(), "world")
	props := map[string]string{"view-distance": "2", "simulation-distance": "2"}
	ops := map[string]string{"ops.json": opsJSONFor(actor)}
	targets := requireBlackboxFiles(t, props, ops, func(s *server.Server) {
		s.WorldDir = goWorld
		s.SetOpLevel(actor, 4)
	})
	defer targets.cleanup()
	toGo, toVanilla := filepath.Join(t.TempDir(), "world"), t.TempDir()
	drawAndSave := func(t *testing.T, peer *conformance.PlayClient) {
		t.Helper()
		checkRandomSequenceCommand(t, peer, "loot replace entity @s inventory.0 9 loot "+igloo,
			"commands.drop.success.multiple", int32(9))
		movingBorderReply(t, capturePlayCommand(t, peer, "loot replace entity @s hotbar.8 1 fish "+fish+" ~ ~ ~"),
			"commands.drop.success.single")
		movingBorderReply(t, capturePlayCommand(t, peer, "save-all flush"), "commands.save.success")
	}

	for _, leg := range []struct{ name, addr, world, copy string }{
		{"vanilla", targets.vanilla, filepath.Join(vanillaDirForDebug, "world"), toGo},
		{"mc-go", targets.mcgo, goWorld, filepath.Join(toVanilla, "world")},
	} {
		t.Run(leg.name, func(t *testing.T) {
			peer := openChatTestPeer(t, leg.addr, actor)
			defer peer.Close()
			checkRandomSequenceCommand(t, peer, "random reset * -17 false false", "commands.random.reset.all.success", int32(0))
			checkRandomDraw(t, peer, igloo, -39)
			drawAndSave(t, peer)
			checkNamedLootInventory(t, leg.world, actor, map[int8]namedLootStack{
				8: {"cod", 1},
				9: {"rotten_flesh", 1}, 10: {"wheat", 3}, 11: {"coal", 2}, 12: {"rotten_flesh", 1},
				13: {"wheat", 3}, 14: {"wheat", 2}, 15: {"rotten_flesh", 1}, 16: {"golden_apple", 1},
			})
			checkRandomSequenceSave(t, leg.world, map[string]any{
				igloo: map[string]any{"source": []int64{7563412115964483845, 250602224514894910}},
				fish:  map[string]any{"source": []int64{-7272307812414862617, -4125032291549151173}},
			})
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
		checkRandomDraw(t, peer, igloo, 77)
		checkRandomDraw(t, peer, fish, 53)
		drawAndSave(t, peer)
		checkNamedLootInventory(t, world, actor, map[int8]namedLootStack{
			8: {"salmon", 1},
			9: {"rotten_flesh", 1}, 10: {"wheat", 2}, 11: {"rotten_flesh", 1}, 12: {"coal", 1},
			13: {"apple", 3}, 14: {"coal", 4}, 15: {"golden_apple", 1},
		})
		checkRandomSequenceSave(t, world, map[string]any{
			igloo: map[string]any{"source": []int64{-6738848321883738475, 8286490137817068509}},
			fish:  map[string]any{"source": []int64{6233109866129223635, -3584880449739558906}},
		})
		checkRandomDraw(t, peer, igloo, 80)
		checkRandomDraw(t, peer, fish, 62)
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

type namedLootStack struct {
	item  string
	count int32
}

func checkNamedLootInventory(t *testing.T, world, actor string, stacks map[int8]namedLootStack) {
	t.Helper()
	checkSavedLootSlots(t, readPlayerSaveNBT(t, world, actor)["Inventory"], stacks)
}

func checkSavedLootSlots(t *testing.T, data any, stacks map[int8]namedLootStack) {
	t.Helper()
	inventory, ok := data.(nbt.List)
	if !ok || inventory.Elem != nbt.TagCompound || len(inventory.Items) != len(stacks) {
		t.Fatalf("saved loot inventory = %#v, want %d typed slots", inventory, len(stacks))
	}
	want := make(map[int8]map[string]any, len(stacks))
	for slot, item := range stacks {
		want[slot] = map[string]any{"Slot": slot, "id": "minecraft:" + item.item, "count": item.count}
	}
	for _, raw := range inventory.Items {
		stack, _ := raw.(map[string]any)
		slot, ok := stack["Slot"].(int8)
		if !ok || !reflect.DeepEqual(stack, want[slot]) {
			t.Fatalf("saved loot slot %d = %#v, want %#v", slot, raw, want[slot])
		}
		delete(want, slot)
	}
}
