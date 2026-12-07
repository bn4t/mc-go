//go:build blackbox

package blackbox

import (
	"fmt"
	"path/filepath"
	"reflect"
	"testing"

	"mc-go/internal/nbt"
	"mc-go/internal/server"
)

type menuTitleSaveFixture struct {
	block, item, defaultTitle          string
	x, z, menu, slots, itemSlot, count int32
}

func TestStyledUtilityMenuTitleParity(t *testing.T) {
	testMenuTitleSaveHandoffs(t, []menuTitleSaveFixture{
		{"furnace", "diamond", "", 8, 8, 14, 39, 0, 2},
		{"blast_furnace", "emerald", "", 10, 8, 10, 39, 0, 3},
		{"smoker", "coal", "", 8, 10, 22, 39, 0, 4},
		{"hopper", "stick", "", 10, 10, 16, 41, 0, 5},
		{"hopper", "quartz", "container.hopper", 12, 10, 16, 41, 0, 6},
	})
}

func TestStyledGenericMenuTitleParity(t *testing.T) {
	testMenuTitleSaveHandoffs(t, []menuTitleSaveFixture{
		{"dispenser", "arrow", "", 8, 8, 6, 45, 0, 2},
		{"dropper", "emerald", "", 10, 8, 6, 45, 0, 3},
		{"shulker_box", "diamond", "", 8, 10, 20, 63, 0, 4},
		{"brewing_stand", "nether_wart", "", 10, 10, 11, 41, 3, 5},
		{"crafter", "stick", "", 12, 10, 7, 46, 0, 6},
		{"dropper", "quartz", "container.dropper", 12, 12, 6, 45, 0, 7},
	})
}

func testMenuTitleSaveHandoffs(t *testing.T, fixtures []menuTitleSaveFixture) {
	t.Helper()
	const actor = "NamedUtility"
	goWorld := filepath.Join(t.TempDir(), "world")
	props := map[string]string{"view-distance": "2", "simulation-distance": "2"}
	ops := map[string]string{"ops.json": opsJSONFor(actor)}
	targets := requireBlackboxFiles(t, props, ops, func(s *server.Server) {
		s.WorldDir = goWorld
		s.SetOpLevel(actor, 4)
	})
	defer targets.cleanup()
	toGo, toVanilla := filepath.Join(t.TempDir(), "world"), t.TempDir()

	verify := func(t *testing.T, addr, dir string, place bool) {
		t.Helper()
		peer := openChatTestPeer(t, addr, actor)
		defer peer.Close()
		movingBorderReply(t, capturePlayCommand(t, peer, "tp @s 9.5 -60 12.5"), "commands.teleport.success.location.single")
		if err := peer.Move(9.5, -60, 12.5, 180, 15, true); err != nil {
			t.Fatal(err)
		}
		for i, f := range fixtures {
			named := f.defaultTitle == ""
			t.Run(fmt.Sprintf("%s-named-%t", f.block, named), func(t *testing.T) {
				tag, styled := styledContainerFixtureName("Utility " + f.block)
				nameField := ""
				var name any
				var title any = map[string]any{"translate": f.defaultTitle}
				if named {
					nameField = "CustomName:" + tag + ","
					name, title = styled, styled
				}
				if place {
					cmd := fmt.Sprintf(`setblock %d -60 %d minecraft:%s{%sItems:[{Slot:%db,id:"minecraft:%s",count:%d}]}`,
						f.x, f.z, f.block, nameField, f.itemSlot, f.item, f.count)
					movingBorderReply(t, capturePlayCommand(t, peer, cmd), "commands.setblock.success")
				}
				movingBorderReply(t, capturePlayCommand(t, peer, "save-all flush"), "commands.save.success")
				saved := zeroLootBlockEntities(t, dir)[[3]int{int(f.x), -60, int(f.z)}]
				wantItems := nbt.List{Elem: nbt.TagCompound, Items: []any{
					map[string]any{"Slot": int8(f.itemSlot), "id": "minecraft:" + f.item, "count": f.count},
				}}
				if saved["id"] != "minecraft:"+f.block || !reflect.DeepEqual(saved["Items"], wantItems) {
					t.Fatalf("saved %s identity or contents = %#v", f.block, saved)
				}
				if !reflect.DeepEqual(saved["CustomName"], name) {
					t.Errorf("saved %s name = %#v, want %#v", f.block, saved["CustomName"], name)
				}
				openStyledContainer(t, peer, [3]int32{f.x, -60, f.z}, int32(i+1), f.menu, f.slots, title,
					map[int32]namedLootStack{f.itemSlot: {f.item, f.count}})
			})
		}
		if place {
			movingBorderReply(t, capturePlayCommand(t, peer, "save-all flush"), "commands.save.success")
		}
	}
	for _, leg := range []struct{ name, addr, dir, copy string }{
		{"vanilla", targets.vanilla, filepath.Join(vanillaDirForDebug, "world"), toGo},
		{"mc-go", targets.mcgo, goWorld, filepath.Join(toVanilla, "world")},
	} {
		t.Run(leg.name, func(t *testing.T) {
			verify(t, leg.addr, leg.dir, true)
			if !t.Failed() {
				cpWorld(t, leg.dir, leg.copy)
			}
		})
	}
	if t.Failed() {
		return
	}
	targets.cleanup()

	t.Run("vanilla-to-go", func(t *testing.T) {
		s, addr, stop := nativeSavePublicServer(t, toGo)
		defer stop()
		s.SetOpLevel(actor, 4)
		verify(t, addr, toGo, false)
	})
	t.Run("go-to-vanilla", func(t *testing.T) {
		port, ok := freePort()
		if !ok {
			t.Fatal("no loopback port for official readback")
		}
		addr, stop := startVanillaInDir(t, blackboxJar(t), port, props, ops, toVanilla)
		defer stop()
		verify(t, addr, filepath.Join(toVanilla, "world"), false)
	})
}
