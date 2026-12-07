//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"maps"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"mc-go/conformance"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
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
			movingBorderReply(t, capturePlayCommand(t, peer, "scoreboard objectives add CargoAttackTicks minecraft.custom:minecraft.play_time"), "commands.scoreboard.objectives.add.success")
			movingBorderReply(t, capturePlayCommand(t, peer, "gamerule minecraft:entity_drops false"), "commands.gamerule.set")
			playerMode := "creative"
			for i, fixture := range []struct {
				name, vehicle string
				seed          int64
				drops         map[namedLootStack]int
				state         [2]int64
				next          int32
				attackMode    string
				entityDrops   bool
			}{
				{"chest-boat", "oak_chest_boat", 0, cargo, unpacked, 68, "", false},
				{"chest-minecart", "chest_minecart", 0, cargo, unpacked, 68, "", false},
				{"hopper-minecart", "hopper_minecart", 0, hopperCargo, [2]int64{576085736165070502, -5607659677326133088}, 65, "", false},
				{"explicit-seed", "oak_chest_boat", 159357, seededCargo, armed, 53, "", false},
				{"attack-creative-chest-boat", "oak_chest_boat", 0, cargo, unpacked, 68, "creative", true},
				{"attack-survival-chest-minecart", "chest_minecart", 0, cargo, unpacked, 68, "survival", true},
				{"attack-survival-hopper-minecart", "hopper_minecart", 0, hopperCargo, [2]int64{576085736165070502, -5607659677326133088}, 65, "survival", false},
				{"attack-survival-explicit-seed", "oak_chest_boat", 159357, seededCargo, armed, 53, "survival", true},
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
					if fixture.attackMode != "" {
						if fixture.attackMode != playerMode {
							movingBorderReply(t, capturePlayCommand(t, peer, "gamemode "+fixture.attackMode+" @s"), "commands.gamemode.success.self")
							playerMode = fixture.attackMode
						}
						movingBorderReply(t, capturePlayCommand(t, peer, fmt.Sprintf("gamerule minecraft:entity_drops %t", fixture.entityDrops)), "commands.gamerule.set")
						movingBorderReply(t, capturePlayCommand(t, peer, "item replace entity @s weapon.mainhand with minecraft:netherite_sword"), "commands.item.entity.set.success.single")
						waitNamedLootAttackCharge(t, peer)
					}
					command := fmt.Sprintf(`summon minecraft:%s 6.5 -60 5.5 {Tags:["named_loot_spill"],NoGravity:1b,LootTable:"%s",LootTableSeed:%dL}`, fixture.vehicle, table, fixture.seed)
					pairing := capturePlayCommand(t, peer, command, server.IDPlaySpawnEntity)
					movingBorderReply(t, pairing, "commands.summon.success")
					flush := capturePlayCommand(t, peer, "save-all flush", server.IDPlaySpawnEntity)
					movingBorderReply(t, flush, "commands.save.success")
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
					wantDrops := fixture.drops
					if fixture.attackMode == "" {
						movingBorderReply(t, capturePlayCommand(t, peer, "kill @e[tag=named_loot_spill]"), "commands.kill.success.single")
					} else {
						checkNamedLootInventory(t, leg.dir, actor, map[int8]namedLootStack{0: {"netherite_sword", 1}})
						id, uuid := trackedNamedLootVehicle(t, peer, fixture.vehicle, append(pairing, flush...))
						if saved := lootVehicleUUID(t, roots[0]); uuid != saved {
							t.Fatalf("attack target UUID = %v, want %v", uuid, saved)
						}
						attackNamedLootVehicle(t, peer, id)
						if fixture.attackMode == "survival" && fixture.entityDrops {
							wantDrops = maps.Clone(wantDrops)
							wantDrops[namedLootStack{fixture.vehicle, 1}]++
						}
					}
					movingBorderReply(t, capturePlayCommand(t, peer, "save-all flush"), "commands.save.success")
					roots, drops = savedNamedVehicleSpill(t, leg.dir)
					if len(roots) != 0 {
						t.Fatalf("destroyed vehicle is still present in native save: %#v", roots)
					}
					if !reflect.DeepEqual(drops, wantDrops) {
						t.Fatalf("persisted drops = %v, want %v", drops, wantDrops)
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
		if stack, ok := savedNamedLootItem(t, row); ok {
			drops[stack]++
		}
	}
	return roots, drops
}

func savedNamedLootItem(t *testing.T, row map[string]any) (namedLootStack, bool) {
	t.Helper()
	if row["id"] != "minecraft:item" {
		return namedLootStack{}, false
	}
	item, _ := row["Item"].(map[string]any)
	id, _ := item["id"].(string)
	count, _ := item["count"].(int32)
	if !strings.HasPrefix(id, "minecraft:") || count <= 0 {
		t.Fatalf("invalid persisted spill item %#v", row)
	}
	return namedLootStack{strings.TrimPrefix(id, "minecraft:"), count}, true
}

// The attack ticker runs on admitted player frames while the world is frozen.
func waitNamedLootAttackCharge(t *testing.T, peer *conformance.PlayClient) {
	t.Helper()
	d := &movingBorderDriver{t: t, ctx: t.Context(), client: peer}
	age := d.age()
	readFrame := func() int32 {
		return readEndReturnInteger(t, d, "scoreboard players get @s CargoAttackTicks", "commands.scoreboard.players.get.success")
	}
	target := readFrame() + 20
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if readFrame() >= target {
			d.expectAge(age)
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("attack recharge did not reach player frame %d", target)
}

// Pin removal of the same tracked entity before flushing the resulting items.
func attackNamedLootVehicle(t *testing.T, peer *conformance.PlayClient, id int32) {
	t.Helper()
	var packet protocol.Buffer
	packet.VarInt(id)
	sendChatWirePacket(t, peer, server.IDPlayAttackSB, packet.Bytes())
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	_, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool {
		if p.ID != server.IDPlayRemoveEntity {
			return false
		}
		r := protocol.NewPacketReader(p.Data)
		count, err := r.VarInt()
		if err != nil || count < 0 || int(count) > r.Remaining() {
			t.Fatalf("invalid Remove Entities packet %x", p.Data)
		}
		found := false
		for range count {
			removed, err := r.VarInt()
			if err != nil {
				t.Fatalf("invalid Remove Entities entry in %x", p.Data)
			}
			found = found || removed == id
		}
		return found
	})
	if err != nil {
		t.Fatalf("attacked vehicle %d was not removed: %v", id, err)
	}
}
