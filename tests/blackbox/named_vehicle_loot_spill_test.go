//go:build blackbox

package blackbox

import (
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"mc-go/internal/nbt"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

func TestNamedVehicleLootSpillParity(t *testing.T) {
	const actor, table = "CargoSpill", "minecraft:chests/igloo_chest"
	unpacked := [2]int64{710913451339265906, -3607530864580689713}
	armed := [2]int64{-7272307812414862617, -4125032291549151173}
	cargo := map[namedLootStack]int{
		{"coal", 1}: 2, {"golden_apple", 1}: 1, {"rotten_flesh", 1}: 3,
		{"wheat", 1}: 4, {"wheat", 2}: 2,
	}
	hopperCargo := map[namedLootStack]int{
		{"golden_apple", 1}: 1, {"rotten_flesh", 1}: 1, {"wheat", 2}: 1, {"wheat", 3}: 2,
	}
	seededCargo := map[namedLootStack]int{
		{"apple", 1}: 3, {"coal", 1}: 2, {"gold_nugget", 1}: 3, {"gold_nugget", 2}: 1,
		{"golden_apple", 1}: 1, {"rotten_flesh", 1}: 1, {"wheat", 1}: 4,
	}
	checkStream := func(t *testing.T, dir string, state [2]int64) {
		t.Helper()
		checkRandomSequenceSave(t, dir, map[string]any{table: map[string]any{"source": state[:]}})
	}
	goWorld := filepath.Join(t.TempDir(), "world")
	targets := requireBlackboxFiles(t,
		map[string]string{"view-distance": "2", "simulation-distance": "2"},
		map[string]string{"ops.json": opsJSONFor(actor)},
		func(s *server.Server) {
			s.WorldDir = goWorld
			s.SetOpLevel(actor, 4)
		})
	defer targets.cleanup()
	for _, leg := range []struct{ name, addr, dir string }{
		{"vanilla", targets.vanilla, filepath.Join(vanillaDirForDebug, "world")},
		{"mc-go", targets.mcgo, goWorld},
	} {
		t.Run(leg.name, func(t *testing.T) {
			peer := openChatTestPeer(t, leg.addr, actor)
			defer peer.Close()
			movingBorderReply(t, capturePlayCommand(t, peer, "tp @s 6.5 -60 3.5"), "commands.teleport.success.location.single")
			movingBorderReply(t, capturePlayCommand(t, peer, "tick freeze"), "commands.tick.status.frozen")
			movingBorderReply(t, capturePlayCommand(t, peer, "gamerule minecraft:entity_drops false"), "commands.gamerule.set")
			for i, fixture := range []struct {
				name, vehicle string
				seed          int64
				drops         map[namedLootStack]int
				state         [2]int64
				next          int32
			}{
				{"chest-boat", "oak_chest_boat", 0, cargo, unpacked, 68},
				{"chest-minecart", "chest_minecart", 0, cargo, unpacked, 68},
				{"hopper-minecart", "hopper_minecart", 0, hopperCargo, [2]int64{576085736165070502, -5607659677326133088}, 65},
				{"explicit-seed", "oak_chest_boat", 159357, seededCargo, armed, 53},
			} {
				t.Run(fixture.name, func(t *testing.T) {
					if i != 0 {
						movingBorderReply(t, capturePlayCommand(t, peer, "kill @e[type=item]"), "commands.kill.success.multiple")
					}
					removed := int32(0)
					if i != 0 {
						removed = 1
					}
					checkRandomSequenceCommand(t, peer, "random reset * -17 false false", "commands.random.reset.all.success", removed)
					checkRandomDraw(t, peer, table, -39)
					command := fmt.Sprintf(`summon minecraft:%s 6.5 -60 5.5 {Tags:["named_loot_spill"],NoGravity:1b,LootTable:"%s",LootTableSeed:%dL}`, fixture.vehicle, table, fixture.seed)
					movingBorderReply(t, capturePlayCommand(t, peer, command), "commands.summon.success")
					movingBorderReply(t, capturePlayCommand(t, peer, "save-all flush"), "commands.save.success")
					roots, drops := savedNamedVehicleSpill(t, leg.dir)
					if len(roots) != 1 || len(drops) != 0 {
						t.Fatalf("before kill saved roots = %d, drops = %v", len(roots), drops)
					}
					if fixture.seed != 0 {
						if roots[0]["id"] != "minecraft:"+fixture.vehicle || roots[0]["LootTable"] != table || roots[0]["LootTableSeed"] != fixture.seed || roots[0]["Items"] != nil {
							t.Fatalf("seeded cargo was not armed: %#v", roots[0])
						}
					} else {
						checkArmedZeroLoot(t, roots[0], "minecraft:"+fixture.vehicle, table)
					}
					checkStream(t, leg.dir, armed)
					movingBorderReply(t, capturePlayCommand(t, peer, "kill @e[tag=named_loot_spill]"), "commands.kill.success.single")
					movingBorderReply(t, capturePlayCommand(t, peer, "save-all flush"), "commands.save.success")
					roots, drops = savedNamedVehicleSpill(t, leg.dir)
					if len(roots) != 0 {
						t.Fatalf("killed vehicle is still present in native save: %#v", roots)
					}
					if !reflect.DeepEqual(drops, fixture.drops) {
						t.Fatalf("persisted drops = %v, want %v", drops, fixture.drops)
					}
					checkStream(t, leg.dir, fixture.state)
					checkRandomDraw(t, peer, table, fixture.next)
				})
				if t.Failed() {
					return
				}
			}
		})
	}
}

func savedNamedVehicleSpill(t *testing.T, dir string) ([]map[string]any, map[namedLootStack]int) {
	t.Helper()
	rows, err := world.LoadEntityRegions(world.DimensionDir(dir, "minecraft:overworld"))
	if err != nil {
		t.Fatal(err)
	}
	var roots []map[string]any
	drops := make(map[namedLootStack]int)
	for _, row := range rows {
		tags, _ := row["Tags"].(nbt.List)
		for _, tag := range tags.Items {
			if tag == "named_loot_spill" {
				roots = append(roots, row)
				break
			}
		}
		if row["id"] != "minecraft:item" {
			continue
		}
		item, _ := row["Item"].(map[string]any)
		id, _ := item["id"].(string)
		count, _ := item["count"].(int32)
		if !strings.HasPrefix(id, "minecraft:") || count <= 0 {
			t.Fatalf("invalid persisted spill item %#v", row)
		}
		drops[namedLootStack{strings.TrimPrefix(id, "minecraft:"), count}]++
	}
	return roots, drops
}
