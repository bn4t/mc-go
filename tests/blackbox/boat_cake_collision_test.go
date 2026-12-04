//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"math"
	"reflect"
	"strings"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// TestBoatCakeCollisionParity measures the boat's bounding box beside cake.
func TestBoatCakeCollisionParity(t *testing.T) {
	const actorName, viewerName = "CakeBoatActor", "CakeBoatWatch"
	targets := requireBlackboxFiles(t,
		map[string]string{"gamemode": "survival", "view-distance": "2", "simulation-distance": "2"},
		map[string]string{"ops.json": opsJSONFor(actorName, viewerName)},
		func(s *server.Server) {
			s.GameMode = server.GameModeSurvival
			s.ViewDistance, s.SimulationDistance = 2, 2
			s.OpsRequired = true
			s.SetOpLevel(actorName, 4)
			s.SetOpLevel(viewerName, 4)
		})
	defer targets.cleanup()

	for _, endpoint := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(endpoint.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
			defer cancel()
			actor := compactSaveOpen(t, ctx, endpoint.addr, 776, actorName)
			viewer := compactSaveOpen(t, ctx, endpoint.addr, 776, viewerName)
			d := movingBorderDriver{t: t, ctx: ctx, client: actor}
			movingBorderReply(t, d.command("fill 5 161 2 11 161 15 minecraft:stone"), "commands.fill.success")
			d.command("fill 5 162 2 11 166 15 minecraft:air")
			placeNoteUsePlayer(t, ctx, actor, [3]float64{6.5, 162, 7.5})
			placeNoteUsePlayer(t, ctx, viewer, [3]float64{5.5, 162, 9.5})
			movingBorderReply(t, d.command("scoreboard objectives add BoatUses minecraft.used:minecraft.oak_boat"),
				"commands.scoreboard.objectives.add.success")
			movingBorderReply(t, d.command("scoreboard players set @s BoatUses 0"), "commands.scoreboard.players.set.success.single")
			movingBorderReply(t, d.command("item replace entity @s weapon.offhand with minecraft:stick 2"),
				"commands.item.entity.set.success.single")
			boatType, ok := server.EntityTypeID("oak_boat")
			if !ok {
				t.Fatal("missing oak boat entity type")
			}
			tx := int32(1900)

			for i, tc := range []struct {
				name, state string
				x           float64
				places      bool
			}{
				{"air_west", "minecraft:air", 7.625, true},
				{"air_east", "minecraft:air", 9.375, true},
				{"intact_west", "minecraft:cake[bites=0]", 7.625, false},
				{"intact_east", "minecraft:cake[bites=0]", 9.375, false},
				{"last_west", "minecraft:cake[bites=6]", 7.625, true},
				{"last_east", "minecraft:cake[bites=6]", 9.375, false},
			} {
				t.Run(tc.name, func(t *testing.T) {
					d.t = t
					z := 4 + 2*i
					landing := [3]float64{tc.x, 162, float64(z) + .5}
					eyeBase := [3]float64{tc.x, 164, landing[2]}
					cell := fmt.Sprintf("8 162 %d", z)
					if tc.state != "minecraft:air" {
						movingBorderReply(t, d.command("setblock "+cell+" "+tc.state), "commands.setblock.success")
					}
					noteUseCondition(t, &d, "if block "+cell+" "+tc.state)
					// Check the footprint's floor and clearance around
					// the central cake. The downward ray uses the stone
					// surface in the adjacent column.
					padX := int(tc.x)
					minX := padX - 1
					if padX == 9 {
						minX = 8
					}
					for bx := minX; bx < minX+3; bx++ {
						var conditions []string
						for bz := z - 1; bz <= z+1; bz++ {
							conditions = append(conditions, fmt.Sprintf("if block %d 161 %d minecraft:stone", bx, bz))
							if bx != 8 || bz != z {
								conditions = append(conditions, fmt.Sprintf("if block %d 162 %d minecraft:air", bx, bz))
							}
						}
						noteUseCondition(t, &d, strings.Join(conditions, " "))
					}
					noteUseCondition(t, &d, fmt.Sprintf(
						"if block %d 163 %d minecraft:air if block %d 164 %d minecraft:air if block %d 165 %d minecraft:air",
						padX, z, padX, z, padX, z))
					if got := countCakeBoatEntities(t, &d, landing); got != 0 {
						t.Fatalf("pre-use station at %v already has %d boats", landing, got)
					}
					movingBorderReply(t, d.command("item replace entity @s weapon.mainhand with minecraft:oak_boat"),
						"commands.item.entity.set.success.single")
					if err := actor.Command(fmt.Sprintf("tp @s %g %g %g 0 90", eyeBase[0], eyeBase[1], eyeBase[2])); err != nil {
						t.Fatal(err)
					}
					waitFractionalPlayerPosition(t, actor, eyeBase)
					if err := actor.Move(eyeBase[0], eyeBase[1], eyeBase[2], 0, 90, false); err != nil {
						t.Fatal(err)
					}
					waitNoteUseTicks(&d)
					tx++
					pose := queryCakeParityTag(t, ctx, actor, tx, actor.EntityID)
					wantPos := nbt.List{Elem: nbt.TagDouble, Items: []any{eyeBase[0], eyeBase[1], eyeBase[2]}}
					wantRotation := nbt.List{Elem: nbt.TagFloat, Items: []any{float32(0), float32(90)}}
					if pose["playerGameType"] != int32(server.GameModeSurvival) || !reflect.DeepEqual(pose["Pos"], wantPos) ||
						!reflect.DeepEqual(pose["Rotation"], wantRotation) {
						t.Fatalf("downward Survival ray was not ready: Pos=%#v Rotation=%#v mode=%v", pose["Pos"], pose["Rotation"], pose["playerGameType"])
					}
					tx++
					hands := [2]noteUseStack{{Item: "minecraft:oak_boat", Count: 1}, {Item: "minecraft:stick", Count: 2}}
					if got := queryNoteUseHands(t, ctx, actor, tx); got != hands {
						t.Fatalf("held setup=%+v, want %+v", got, hands)
					}
					score := func() int32 {
						return readEndReturnInteger(t, &d, "scoreboard players get @s BoatUses", "commands.scoreboard.players.get.success")
					}
					before := score()
					noteUseCondition(t, &d, fmt.Sprintf("unless entity @e[x=%g,y=%g,z=%g,distance=..1.5]", landing[0], landing[1], landing[2]))
					noteUseFence(t, ctx, actor, "boat-owner-ready-"+tc.name, nil)
					noteUseFence(t, ctx, viewer, "boat-watcher-ready-"+tc.name, nil)

					seq := int32(420 + i)
					var use protocol.Buffer
					use.VarInt(0)
					use.VarInt(seq)
					use.Float(0)
					use.Float(90)
					if err := actor.SendPacket(server.IDPlayUseItemSB, use.Bytes()); err != nil {
						t.Fatal(err)
					}
					var owner, watcher []cakeBoatSpawn
					seeOwner := func(p conformance.Packet) { owner = observeCakeBoat(t, owner, p, boatType, landing) }
					seeWatcher := func(p conformance.Packet) { watcher = observeCakeBoat(t, watcher, p, boatType, landing) }
					waitNoteUsePacket(t, ctx, actor, fmt.Sprintf("boat use ACK %d", seq), func(p conformance.Packet) bool {
						seeOwner(p)
						if p.ID != server.IDPlayBlockChangedAck {
							return false
						}
						r := protocol.NewPacketReader(p.Data)
						got, err := r.VarInt()
						if err != nil || got != seq || r.Remaining() != 0 {
							t.Fatalf("wrong boat use ACK: want %d, received %x", seq, p.Data)
						}
						return true
					})
					from, to := waitNotePlaybackTicks(t, ctx, actor, 4, seeOwner)
					noteUseFence(t, ctx, actor, "boat-owner-after-"+tc.name, seeOwner)
					noteUseFence(t, ctx, viewer, "boat-watcher-after-"+tc.name, seeWatcher)
					tx++
					after := queryNoteUseHands(t, ctx, actor, tx)
					end := score()
					live := countCakeBoatEntities(t, &d, landing)
					noteUseCondition(t, &d, "if block "+cell+" "+tc.state)
					t.Logf("ack=%d world=%d->%d cake=%s landing=%v owner=%+v watcher=%+v live=%d held=%+v->%+v used=%d->%d",
						seq, from, to, tc.state, landing, owner, watcher, live, hands, after, before, end)

					if !tc.places {
						if live != 0 || len(owner) != 0 || len(watcher) != 0 || after != hands || end != before {
							t.Errorf("blocked boat must keep its stack and stat without spawning a boat")
						}
						return
					}

					hands[0] = noteUseStack{}
					if live != 1 || after != hands || end != before+1 || len(owner) != 1 || len(watcher) != 1 || owner[0] != watcher[0] {
						t.Errorf("clear boat placement must spawn one live boat, pair it to both players, consume one item and award one stat")
						return
					}
					// A downward ray can pick up a tiny horizontal
					// offset from the endpoint's trigonometry. This
					// envelope stays inside the tested support and
					// preserves every overlap with the cake edges.
					tolerance := [3]float64{.001, 1e-6, .001}
					for axis, got := range owner[0].pos {
						if math.Abs(got-landing[axis]) > tolerance[axis] {
							t.Errorf("boat spawn position=%v, want the adjacent support surface at %v within %v", owner[0].pos, landing, tolerance)
							break
						}
					}
				})
			}
		})
	}
}

type cakeBoatSpawn struct {
	id   int32
	uuid [16]byte
	pos  [3]float64
}

func observeCakeBoat(t *testing.T, spawns []cakeBoatSpawn, p conformance.Packet, boatType int32, landing [3]float64) []cakeBoatSpawn {
	t.Helper()
	if p.ID != server.IDPlaySpawnEntity {
		return spawns
	}
	r := protocol.NewPacketReader(p.Data)
	id, a := r.VarInt()
	uuid, b := r.UUID()
	kind, c := r.VarInt()
	if a != nil || b != nil || c != nil {
		t.Fatalf("bad Add Entity header: %x", p.Data)
	}
	if kind != boatType {
		return spawns
	}
	var pos [3]float64
	for i := range pos {
		value, err := r.Double()
		if err != nil || math.IsNaN(value) || math.IsInf(value, 0) {
			t.Fatalf("bad boat Add Entity position: %x", p.Data)
		}
		pos[i] = value
	}
	if math.Abs(pos[2]-landing[2]) < .75 {
		if id <= 0 || uuid == ([16]byte{}) {
			t.Fatalf("bad boat Add Entity identity: %x", p.Data)
		}
		spawns = append(spawns, cakeBoatSpawn{id: id, uuid: uuid, pos: pos})
	}
	return spawns
}

func countCakeBoatEntities(t *testing.T, d *movingBorderDriver, landing [3]float64) int32 {
	t.Helper()
	selector := fmt.Sprintf("@e[type=minecraft:oak_boat,x=%g,y=%g,z=%g,distance=..0.75]", landing[0], landing[1], landing[2])
	for _, packet := range d.command("execute if entity " + selector) {
		if packet.ID != server.IDPlaySystemChatCB {
			continue
		}
		key, args, ok := componentArgs(fmt.Sprintf("%#x:%s", packet.ID, packet.Data))
		if !ok {
			continue
		}
		if key == "commands.execute.conditional.fail" && len(args) == 0 {
			return 0
		}
		if key == "commands.execute.conditional.pass_count" && len(args) == 1 {
			if count, ok := unwrapComponentArgument(args[0]).(int32); ok && count > 0 {
				return count
			}
		}
	}
	t.Fatalf("missing typed live boat count at %v", landing)
	return 0
}
