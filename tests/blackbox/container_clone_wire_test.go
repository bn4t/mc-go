package blackbox

import (
	"testing"

	"mc-go/internal/server"
	"mc-go/internal/world"
)

func TestContainerCloneCursorWireParity(t *testing.T) {
	const name = "CloneCursorWire"
	targets := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor(name)}, nil)
	defer targets.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			d := newClickDriverOn(t, target.addr, name, "minecraft:chest", 2, [][2]string{
				{"hotbar.0", "minecraft:stone 5"}, {"hotbar.1", "minecraft:dirt 2"},
			}, nil)
			stone := stackKey(server.ItemStack{ID: world.ItemIDs["stone"], Count: 5})
			dirt := stackKey(server.ItemStack{ID: world.ItemIDs["dirt"], Count: 2})
			clone := stackKey(server.ItemStack{ID: world.ItemIDs["dirt"], Count: 64})
			check := func(t *testing.T, slots map[int32]string, stoneSlot, dirtSlot int16, wantCursor, wantStone string) {
				t.Helper()
				if gotStone, gotDirt := slots[int32(stoneSlot)], slots[int32(dirtSlot)]; d.snap.carried != wantCursor || gotStone != wantStone || gotDirt != dirt {
					t.Fatalf("cursor=%q stone slot=%q dirt slot=%q, want %q, %q, %q", d.snap.carried, gotStone, gotDirt, wantCursor, wantStone, dirt)
				}
			}
			for _, window := range []struct {
				name             string
				player           bool
				stone, dirt, put int16
			}{
				{"chest", false, 54, 55, 0},
				{"player", true, 36, 37, 10},
			} {
				t.Run(window.name, func(t *testing.T) {
					slots := d.snap.menu
					if window.player {
						d.close()
						d.click("inventory-sync", 10, 0, 0, true, true)
						slots = d.snap.p0
					}
					check(t, slots, window.stone, window.dirt, "-", stone)
					d.click("pickup-stone", window.stone, 0, 0, window.player, false)
					check(t, slots, window.stone, window.dirt, stone, "-")
					d.click("occupied-cursor", window.dirt, 2, 3, window.player, false)
					check(t, slots, window.stone, window.dirt, stone, "-")
					d.click("replace-stone", window.stone, 0, 0, window.player, false)
					check(t, slots, window.stone, window.dirt, "-", stone)
					d.click("clone-with-button-zero", window.dirt, 0, 3, window.player, false)
					check(t, slots, window.stone, window.dirt, clone, stone)
					d.click("place-clone", window.put, 0, 0, window.player, false)
					check(t, slots, window.stone, window.dirt, "-", stone)
				})
			}
		})
	}
}
