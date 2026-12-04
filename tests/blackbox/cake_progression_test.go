//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

// TestCakeProgressionParity checks first, middle and final cake bites and
// the corresponding full-food control on protocol 776.
func TestCakeProgressionParity(t *testing.T) {
	const actorName, watcherName = "CakeSliceActor", "CakeSliceWatch"
	targets := requireBlackboxFiles(t,
		map[string]string{"gamemode": "survival", "view-distance": "2", "simulation-distance": "2"},
		map[string]string{"ops.json": opsJSONFor(actorName, watcherName)},
		func(s *server.Server) {
			s.GameMode = server.GameModeSurvival
			s.ViewDistance, s.SimulationDistance = 2, 2
			s.OpsRequired = true
			s.SetOpLevel(actorName, 4)
			s.SetOpLevel(watcherName, 4)
		})
	defer targets.cleanup()

	for _, endpoint := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(endpoint.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
			defer cancel()
			actor := compactSaveOpen(t, ctx, endpoint.addr, 776, actorName)
			watcher := compactSaveOpen(t, ctx, endpoint.addr, 776, watcherName)
			d := movingBorderDriver{t: t, ctx: ctx, client: actor}
			movingBorderReply(t, d.command("fill 4 161 5 11 161 12 minecraft:dirt"), "commands.fill.success")
			placeNoteUsePlayer(t, ctx, actor, [3]float64{7.5, 162, 9.5})
			placeNoteUsePlayer(t, ctx, watcher, [3]float64{8.5, 162, 10.5})
			movingBorderReply(t, d.command("gamerule minecraft:natural_health_regeneration false"), "commands.gamerule.set")
			movingBorderReply(t, d.command("gamerule minecraft:block_drops true"), "commands.gamerule.set")
			movingBorderReply(t, d.command("scoreboard objectives add CakeSlices minecraft.custom:minecraft.eat_cake_slice"), "commands.scoreboard.objectives.add.success")
			movingBorderReply(t, d.command("scoreboard players set @s CakeSlices 0"), "commands.scoreboard.players.set.success.single")
			noteUseCondition(t, &d, "if entity @s[gamemode=survival]")
			tx := int32(1200)
			wantFood := cakeParityFood{level: 20, saturation: 5}
			var wantSlices int32

			for i, lane := range []struct {
				name, main   string
				bites, after int
			}{
				{name: "full_middle_stick", main: "stick", bites: 3, after: 3},
				{name: "hungry_first_empty", main: "air", bites: 0, after: 1},
				{name: "hungry_middle_stick", main: "stick", bites: 3, after: 4},
				{name: "hungry_last_placeable", main: "cobblestone", bites: 6, after: -1},
			} {
				if !t.Run(lane.name, func(t *testing.T) {
					d.t = t
					cell := [3]int32{int32(5 + i), 162, 7}
					// The native top face spans X=(1+2*bites)/16 to
					// 15/16. Click its remaining center on every cake.
					hit := [3]float32{float32(8+lane.bites) / 16, 0.5, 0.5}
					neighbor := [3]int32{cell[0], cell[1] + 1, cell[2]}

					if i == 1 {
						wantFood = cakeParityFood{level: 11, exhaustion: 4}
						prepareCakeParityHunger(t, ctx, &d, &tx, wantFood)
					}
					coords := fmt.Sprintf("%d %d %d", cell[0], cell[1], cell[2])
					pastFace := fmt.Sprintf("%d %d %d", neighbor[0], neighbor[1], neighbor[2])
					support := fmt.Sprintf("%d %d %d", cell[0], cell[1]-1, cell[2])
					initial := fmt.Sprintf("minecraft:cake[bites=%d]", lane.bites)
					movingBorderReply(t, d.command("setblock "+coords+" "+initial), "commands.setblock.success")
					install := "item replace entity @s weapon.mainhand with minecraft:" + lane.main
					wantHands := [2]noteUseStack{}
					if lane.main != "air" {
						install += " 3"
						wantHands[0] = noteUseStack{Item: "minecraft:" + lane.main, Count: 3}
					}
					movingBorderReply(t, d.command(install), "commands.item.entity.set.success.single")
					noteUseCondition(t, &d, "if block "+coords+" "+initial+" if block "+support+" minecraft:dirt if block "+pastFace+" minecraft:air")
					tx++
					hands := queryNoteUseHands(t, ctx, actor, tx)
					if hands != wantHands {
						t.Fatalf("held setup=%+v, want %+v", hands, wantHands)
					}
					tx++
					if before := readCakeParityFood(t, ctx, actor, tx); before != wantFood {
						t.Fatalf("food before=%+v, want %+v", before, wantFood)
					}
					score := func() int32 {
						return readEndReturnInteger(t, &d, "scoreboard players get @s CakeSlices", "commands.scoreboard.players.get.success")
					}
					if before := score(); before != wantSlices {
						t.Fatalf("cake slice score before=%d, want %d", before, wantSlices)
					}
					if before := countCakeProgressDrops(t, &d, cell); before != 0 {
						t.Fatalf("setup has %d cake item entities at %v", before, cell)
					}

					waitNoteUseTicks(&d)
					noteUseFence(t, ctx, actor, "cake-owner-ready-"+lane.name, nil)
					noteUseFence(t, ctx, watcher, "cake-watcher-ready-"+lane.name, nil)

					seq := int32(300 + i)
					var use protocol.Buffer
					use.VarInt(0)
					use.Position(cell[0], cell[1], cell[2])
					use.VarInt(1)
					for _, v := range hit {
						use.Float(v)
					}
					use.Bool(false)
					use.Bool(false)
					use.VarInt(seq)
					if err := actor.SendPacket(server.IDPlayUseItemOnSB, use.Bytes()); err != nil {
						t.Fatal(err)
					}

					var owner, other cakeParityTrace
					seeOwner := func(p conformance.Packet) { owner.observe(t, p, cell, neighbor) }
					seeOther := func(p conformance.Packet) { other.observe(t, p, cell, neighbor) }
					waitNoteUsePacket(t, ctx, actor, fmt.Sprintf("action acknowledgment %d", seq), func(p conformance.Packet) bool {
						seeOwner(p)
						if p.ID != server.IDPlayBlockChangedAck {
							return false
						}
						r := protocol.NewPacketReader(p.Data)
						got, err := r.VarInt()
						if err != nil || got != seq || r.Remaining() != 0 {
							t.Fatalf("expected complete action ack %d, received %x", seq, p.Data)
						}
						return true
					})
					from, to := waitNotePlaybackTicks(t, ctx, actor, 4, seeOwner)
					noteUseFence(t, ctx, watcher, "cake-watcher-after-"+lane.name, seeOther)

					ate := lane.after != lane.bites
					if ate {
						wantFood.level += 2
						wantFood.saturation += 0.4
						wantSlices++
					}
					wantState, wantBlock := world.Air, "minecraft:air"
					if lane.after >= 0 {
						var ok bool
						bites := fmt.Sprint(lane.after)
						wantState, ok = world.BlockStateOf("cake", map[string]string{"bites": bites})
						if !ok {
							t.Fatalf("missing cake state for bites=%d", lane.after)
						}
						wantBlock = "minecraft:cake[bites=" + bites + "]"
					}
					noteUseCondition(t, &d, "if block "+coords+" "+wantBlock+" if block "+pastFace+" minecraft:air")
					tx++
					if after := readCakeParityFood(t, ctx, actor, tx); after != wantFood {
						t.Errorf("food after=%+v, want %+v", after, wantFood)
					}
					tx++
					if finalHands := queryNoteUseHands(t, ctx, actor, tx); finalHands != hands {
						t.Errorf("held after=%+v, want %+v", finalHands, hands)
					}
					if after := score(); after != wantSlices {
						t.Errorf("cake slice score=%d, want %d", after, wantSlices)
					}
					owner.candleParityTrace.check(t, "owner", wantState, world.Air, false, true, true)
					other.candleParityTrace.check(t, "watcher", wantState, world.Air, false, ate, false)
					if (len(owner.vitals) > 0) != ate || len(other.vitals) != 0 {
						t.Errorf("Set Health owner=%+v watcher=%+v, want actor food update only after a bite", owner.vitals, other.vitals)
					}
					for _, vitals := range owner.vitals {
						want := cakeParityVitals{health: 20, food: wantFood.level, saturation: wantFood.saturation}
						if vitals != want {
							t.Errorf("Set Health=%+v, want %+v", vitals, want)
						}
					}
					if live := countCakeProgressDrops(t, &d, cell); live != 0 || len(owner.drops) != 0 || len(other.drops) != 0 {
						t.Errorf("cake use at %v spawned item entities owner=%v watcher=%v live cakes=%d",
							cell, owner.drops, other.drops, live)
					}
					t.Logf("ack=%d world=%d->%d target=%s->%s food=%+v slices=%d",
						seq, from, to, initial, wantBlock, wantFood, wantSlices)
				}) {
					return
				}
			}
		})
	}
}

func countCakeProgressDrops(t *testing.T, d *movingBorderDriver, p [3]int32) int32 {
	t.Helper()
	selector := fmt.Sprintf(`@e[type=minecraft:item,x=%g,y=%g,z=%g,distance=..1.25,nbt={Item:{id:"minecraft:cake"}}]`,
		float64(p[0])+.5, float64(p[1])+.5, float64(p[2])+.5)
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
	t.Fatalf("missing typed live cake item count near %v", p)
	return 0
}
