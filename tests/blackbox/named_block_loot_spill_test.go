//go:build blackbox

package blackbox

import (
	"fmt"
	"maps"
	"path/filepath"
	"reflect"
	"testing"

	"mc-go/internal/server"
	"mc-go/internal/world"
)

func TestNamedBlockLootSpillParity(t *testing.T) {
	const actor, table = "BlockSpill", "minecraft:chests/igloo_chest"
	pos := [3]int{8, -60, 8}
	armed := [2]int64{-7272307812414862617, -4125032291549151173}
	unpacked := [2]int64{710913451339265906, -3607530864580689713}
	seededSlots, namedSlots := iglooLoot27SlotFixtures()
	dropsFromSlots := func(slots map[int8]namedLootStack) map[namedLootStack]int {
		out := make(map[namedLootStack]int)
		for _, stack := range slots {
			out[stack]++
		}
		return out
	}
	named, seeded := dropsFromSlots(namedSlots), dropsFromSlots(seededSlots)
	namedWithBarrel := maps.Clone(named)
	namedWithBarrel[namedLootStack{"barrel", 1}]++
	namedWithChest := maps.Clone(named)
	namedWithChest[namedLootStack{"chest", 1}]++
	fixtures := []struct {
		name, block, operation, receipt string
		seed                            int64
		blockDrops                      bool
		drops                           map[namedLootStack]int
		state                           [2]int64
		next                            int32
		resourceStream                  string
	}{
		{"chest-replace", "chest", "setblock 8 -60 8 air replace", "commands.setblock.success", 0, true, map[namedLootStack]int{}, armed, 53, ""},
		{"chest-destroy", "chest", "setblock 8 -60 8 air destroy", "commands.setblock.success", 0, false, named, unpacked, 68, "minecraft:blocks/chest"},
		{"barrel-fill-destroy", "barrel", "fill 8 -60 8 8 -60 8 air destroy", "commands.fill.success", 0, true, namedWithBarrel, unpacked, 68, "minecraft:blocks/barrel"},
		{"barrel-explicit-seed", "barrel", "setblock 8 -60 8 air destroy", "commands.setblock.success", 159357, false, seeded, armed, 53, "minecraft:blocks/barrel"},
		{"chest-repeated-destroy", "chest", "setblock 8 -60 8 air destroy", "commands.setblock.success", 0, true, namedWithChest, unpacked, 68, "minecraft:blocks/chest"},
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
			movingBorderReply(t, capturePlayCommand(t, peer, "tp @s 6.5 -59 3.5"), "commands.teleport.success.location.single")
			movingBorderReply(t, capturePlayCommand(t, peer, "gamemode spectator @s"), "commands.gamemode.success.self")
			movingBorderReply(t, capturePlayCommand(t, peer, "tick freeze"), "commands.tick.status.frozen")
			checkRandomSequenceCommand(t, peer, "random reset * -17 false false", "commands.random.reset.all.success", int32(0))
			resourceStates := make(map[string]any)
			checkStream := func(t *testing.T, cargo [2]int64) {
				t.Helper()
				want := maps.Clone(resourceStates)
				want[table] = map[string]any{"source": cargo[:]}
				checkRandomSequenceSave(t, leg.dir, want)
			}
			for _, fixture := range fixtures {
				ok := t.Run(fixture.name, func(t *testing.T) {
					// Clearing previous drops is optional on the replacement control.
					capturePlayCommand(t, peer, "kill @e[type=item]")
					checkRandomSequenceCommand(t, peer, "random reset "+table, "commands.random.reset.success", table)
					checkRandomDraw(t, peer, table, -39)
					movingBorderReply(t, capturePlayCommand(t, peer, fmt.Sprintf("gamerule minecraft:block_drops %t", fixture.blockDrops)), "commands.gamerule.set")
					nameTag, name := styledContainerFixtureName("Command " + fixture.name)
					place := fmt.Sprintf(`setblock 8 -60 8 minecraft:%s{CustomName:%s,LootTable:"%s",LootTableSeed:%dL}`, fixture.block, nameTag, table, fixture.seed)
					movingBorderReply(t, capturePlayCommand(t, peer, place), "commands.setblock.success")
					movingBorderReply(t, capturePlayCommand(t, peer, "save-all flush"), "commands.save.success")
					be := zeroLootBlockEntities(t, leg.dir)[pos]
					if !reflect.DeepEqual(be["CustomName"], name) {
						t.Fatalf("source title = %#v, want %#v", be["CustomName"], name)
					}
					if fixture.seed == 0 {
						checkArmedZeroLoot(t, be, "minecraft:"+fixture.block, table)
					} else if be["id"] != "minecraft:"+fixture.block || be["LootTable"] != table ||
						be["LootTableSeed"] != fixture.seed || be["Items"] != nil {
						t.Fatalf("expected armed explicit seed, got %#v", be)
					}
					before := savedNamedBlockLootDrops(t, leg.dir)
					if len(before) != 0 {
						t.Fatalf("pre-removal drops: %v", before)
					}
					checkStream(t, armed)
					movingBorderReply(t, capturePlayCommand(t, peer, fixture.operation), fixture.receipt)
					movingBorderReply(t, capturePlayCommand(t, peer, "save-all flush"), "commands.save.success")
					if be := zeroLootBlockEntities(t, leg.dir)[pos]; be != nil {
						t.Fatalf("removed block entity still saved: %#v", be)
					}
					checkNamedContainerDrops(t, leg.dir, fixture.block, name, fixture.drops)
					_, existed := resourceStates[fixture.resourceStream]
					if fixture.resourceStream != "" && !existed {
						resourceStates[fixture.resourceStream] = map[string]any{
							"source": []int64{605555672021487579, 8885424015030566940},
						}
					}
					checkStream(t, fixture.state)
					checkRandomDraw(t, peer, table, fixture.next)
					if fixture.resourceStream != "" {
						if existed {
							checkRandomDraw(t, peer, fixture.resourceStream, 53)
							resourceStates[fixture.resourceStream] = map[string]any{
								"source": []int64{-8793484151058459215, -754277424444918234},
							}
						} else {
							checkRandomDraw(t, peer, fixture.resourceStream, -39)
							resourceStates[fixture.resourceStream] = map[string]any{"source": armed[:]}
						}
					}
				})
				if !ok {
					return
				}
			}
		})
	}
}

func savedNamedBlockLootDrops(t *testing.T, dir string) map[namedLootStack]int {
	t.Helper()
	rows, err := world.LoadEntityRegions(world.DimensionDir(dir, "minecraft:overworld"))
	if err != nil {
		t.Fatal(err)
	}
	drops := make(map[namedLootStack]int)
	for _, row := range rows {
		if stack, ok := savedNamedLootItem(t, row); ok {
			drops[stack]++
		}
	}
	return drops
}
