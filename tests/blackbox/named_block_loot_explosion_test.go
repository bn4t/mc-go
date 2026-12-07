//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"maps"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

func TestNamedBlockLootTNTParity(t *testing.T) {
	const actor, table = "LootBlast", "minecraft:chests/igloo_chest"
	pos := [3]int{8, 120, 8}
	_, namedSlots := iglooLoot27SlotFixtures()
	cargo := make(map[namedLootStack]int)
	for _, stack := range namedSlots {
		cargo[stack]++
	}
	withChest, withBarrel := maps.Clone(cargo), maps.Clone(cargo)
	withChest[namedLootStack{"chest", 1}]++
	withBarrel[namedLootStack{"barrel", 1}]++
	seeded := []int64{605555672021487579, 8885424015030566940}
	armed := []int64{-7272307812414862617, -4125032291549151173}
	cargoAfter := []int64{710913451339265906, -3607530864580689713}
	afterThree := []int64{6233109866129223635, -3584880449739558906}
	afterFour := []int64{-8289763465917714705, -650301765584160667}
	fixtures := []struct {
		name, block       string
		decay, blockDrops bool
		advance           bool
		before, after     []int64
		drops             map[namedLootStack]int
		next              int32
	}{
		{"chest-no-decay", "chest", false, true, false, nil, seeded, withChest, -39},
		{"chest-styled-no-decay", "chest", false, true, false, nil, seeded, withChest, -39},
		{"chest-decayed", "chest", true, true, false, nil, armed, cargo, 53},
		{"barrel-survives-decay", "barrel", true, true, true, afterThree, afterFour, withBarrel, 56},
		{"barrel-block-drops-off", "barrel", false, false, false, nil, seeded, cargo, -39},
		{"barrel-decay-and-block-drops-off", "barrel", true, false, true, afterThree, afterFour, cargo, 56},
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
			movingBorderReply(t, capturePlayCommand(t, peer, "tp @s 3.5 120 8.5"), "commands.teleport.success.location.single")
			movingBorderReply(t, capturePlayCommand(t, peer, "gamemode spectator @s"), "commands.gamemode.success.self")
			movingBorderReply(t, capturePlayCommand(t, peer, "tick freeze"), "commands.tick.status.frozen")
			for _, fixture := range fixtures {
				if !t.Run(fixture.name, func(t *testing.T) {
					capturePlayCommand(t, peer, "kill @e[type=item]")
					movingBorderReply(t, capturePlayCommand(t, peer, "random reset * -17 false false"), "commands.random.reset.all.success")
					checkRandomDraw(t, peer, table, -39)
					resource := "minecraft:blocks/" + fixture.block
					if fixture.advance {
						for _, draw := range []int32{-39, 53, 49} {
							checkRandomDraw(t, peer, resource, draw)
						}
					}
					movingBorderReply(t, capturePlayCommand(t, peer, fmt.Sprintf("gamerule minecraft:tnt_explosion_drop_decay %t", fixture.decay)), "commands.gamerule.set")
					movingBorderReply(t, capturePlayCommand(t, peer, fmt.Sprintf("gamerule minecraft:block_drops %t", fixture.blockDrops)), "commands.gamerule.set")
					label := "Survey " + fixture.name
					var name any = label
					nameTag := fmt.Sprintf("%q", label)
					if fixture.name == "chest-styled-no-decay" || fixture.name == "barrel-survives-decay" {
						nameTag = fmt.Sprintf(`{text:%q,color:"gold",bold:1b,extra:[{text:" stores",italic:1b}]}`, label)
						name = map[string]any{
							"text": label, "color": "gold", "bold": int8(1),
							"extra": nbt.List{Elem: nbt.TagCompound, Items: []any{map[string]any{"text": " stores", "italic": int8(1)}}},
						}
					}
					place := fmt.Sprintf(`setblock 8 120 8 minecraft:%s{CustomName:%s,LootTable:"%s"}`, fixture.block, nameTag, table)
					movingBorderReply(t, capturePlayCommand(t, peer, place), "commands.setblock.success")
					movingBorderReply(t, capturePlayCommand(t, peer, "save-all flush"), "commands.save.success")
					container := zeroLootBlockEntities(t, leg.dir)[pos]
					checkArmedZeroLoot(t, container, "minecraft:"+fixture.block, table)
					if !reflect.DeepEqual(container["CustomName"], name) {
						t.Fatalf("armed container name = %#v, want %#v", container["CustomName"], name)
					}
					if actual := savedNamedBlockLootDrops(t, leg.dir); len(actual) != 0 {
						t.Fatalf("pre-explosion drops = %v", actual)
					}
					before := map[string]any{table: map[string]any{"source": armed}}
					if fixture.before != nil {
						before[resource] = map[string]any{"source": fixture.before}
					}
					checkRandomSequenceSave(t, leg.dir, before)

					movingBorderReply(t, capturePlayCommand(t, peer, `summon tnt 8.5 120 8.5 {NoGravity:1b,Motion:[0d,0d,0d],fuse:1,explosion_power:4f}`), "commands.summon.success")
					stepNamedLootExplosion(t, peer)
					movingBorderReply(t, capturePlayCommand(t, peer, "save-all flush"), "commands.save.success")
					if be := zeroLootBlockEntities(t, leg.dir)[pos]; be != nil {
						t.Fatalf("exploded container still saved: %#v", be)
					}
					checkNamedContainerDrops(t, leg.dir, fixture.block, name, fixture.drops)
					if fixture.drops[namedLootStack{fixture.block, 1}] != 0 {
						command := fmt.Sprintf(`execute if entity @e[type=item,nbt={Item:{id:"minecraft:%s",components:{"minecraft:custom_name":%s}}}]`, fixture.block, nameTag)
						args := movingBorderReply(t, capturePlayCommand(t, peer, command), "commands.execute.conditional.pass_count")
						if len(args) != 1 || args[0] != int32(1) {
							t.Fatalf("live item name matched %#v entities, want one", args)
						}
					}
					checkRandomSequenceSave(t, leg.dir, map[string]any{
						table:    map[string]any{"source": cargoAfter},
						resource: map[string]any{"source": fixture.after},
					})
					checkRandomDraw(t, peer, table, 68)
					checkRandomDraw(t, peer, resource, fixture.next)
				}) {
					return
				}
			}
		})
	}
}

func checkNamedContainerDrops(t *testing.T, dir, block string, name any, want map[namedLootStack]int) {
	t.Helper()
	rows, err := world.LoadEntityRegions(world.DimensionDir(dir, "minecraft:overworld"))
	if err != nil {
		t.Fatal(err)
	}
	actual := make(map[namedLootStack]int)
	for _, row := range rows {
		stack, ok := savedNamedLootItem(t, row)
		if !ok {
			continue
		}
		item := row["Item"].(map[string]any)
		components, _ := item["components"].(map[string]any)
		if stack.item == block {
			if len(components) != 1 || !reflect.DeepEqual(components["minecraft:custom_name"], name) {
				t.Errorf("saved %s drop components = %#v, want custom name %#v", block, components, name)
			}
		} else if len(components) != 0 {
			t.Errorf("saved cargo %s has unexpected components %#v", stack.item, components)
		}
		actual[stack]++
	}
	if !maps.Equal(actual, want) {
		t.Errorf("saved drops = %v, want %v", actual, want)
	}
}

func stepNamedLootExplosion(t *testing.T, peer *conformance.PlayClient) {
	const explodeID = 0x24
	t.Helper()
	d := &movingBorderDriver{t: t, ctx: t.Context(), client: peer}
	before := d.age()
	packets := capturePlayCommand(t, peer, "tick step 1", explodeID)
	movingBorderReply(t, packets, "commands.tick.step.success")
	found := false
	match := func(packet conformance.Packet) bool {
		return packet.ID == explodeID
	}
	var explosion conformance.Packet
	for _, packet := range packets {
		if match(packet) {
			explosion, found = packet, true
			break
		}
	}
	if !found {
		ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
		defer cancel()
		var err error
		explosion, err = peer.WaitPacket(ctx, match)
		if err != nil {
			t.Fatalf("TNT did not explode on the stepped tick: %v", err)
		}
	}
	got := decodeExplode(t, explosion.Data)
	if got.x != 8.5 || got.z != 8.5 || got.y < 120 || got.y > 120.1 || got.radius != 4 {
		t.Fatalf("unexpected TNT explosion: %+v", got)
	}
	d.expectAge(before + 1)
}
