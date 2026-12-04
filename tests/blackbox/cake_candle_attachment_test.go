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

func TestCakeCandleAttachmentParity(t *testing.T) {
	const actorName, watcherName = "CakeAttachActor", "CakeAttachWatch"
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
			for _, objective := range []struct{ name, criterion string }{
				{"AttachRed", "minecraft.used:minecraft.red_candle"},
				{"AttachSlices", "minecraft.custom:minecraft.eat_cake_slice"},
			} {
				movingBorderReply(t, d.command("scoreboard objectives add "+objective.name+" "+objective.criterion), "commands.scoreboard.objectives.add.success")
				movingBorderReply(t, d.command("scoreboard players set @s "+objective.name+" 0"), "commands.scoreboard.players.set.success.single")
			}
			noteUseCondition(t, &d, "if entity @s[gamemode=survival]")
			tx := int32(1500)
			wantFood := cakeParityFood{level: 20, saturation: 5}
			var wantRedUses, wantSlices int32

			for i, lane := range []struct {
				name, item     string
				bites          int
				attaches, eats bool
			}{
				{name: "full_partial_red", item: "red_candle", bites: 3},
				{name: "hungry_fresh_red", item: "red_candle", attaches: true},
				{name: "hungry_partial_red", item: "red_candle", bites: 3, eats: true},
				{name: "hungry_partial_stick", item: "stick", bites: 3, eats: true},
			} {
				if !t.Run(lane.name, func(t *testing.T) {
					d.t = t
					if i == 1 {
						wantFood = cakeParityFood{level: 11, exhaustion: 4}
						prepareCakeParityHunger(t, ctx, &d, &tx, wantFood)
					}
					cell := [3]int32{int32(5 + i), 162, 7}
					above, below := cell, cell
					above[1]++
					below[1]--
					bites := fmt.Sprint(lane.bites)
					plain := "minecraft:cake[bites=" + bites + "]"
					initial, ok := world.BlockStateOf("cake", map[string]string{"bites": bites})
					if !ok {
						t.Fatalf("missing original cake state %s", plain)
					}
					movingBorderReply(t, d.command("setblock "+cakeAttachmentPos(cell)+" "+plain), "commands.setblock.success")
					movingBorderReply(t, d.command("item replace entity @s weapon.mainhand with minecraft:"+lane.item+" 3"), "commands.item.entity.set.success.single")
					noteUseCondition(t, &d, "if block "+cakeAttachmentPos(cell)+" "+plain+
						" if block "+cakeAttachmentPos(above)+" minecraft:air if block "+cakeAttachmentPos(below)+" minecraft:dirt")
					tx++
					beforeHands := queryNoteUseHands(t, ctx, actor, tx)
					wantHands := [2]noteUseStack{{Item: "minecraft:" + lane.item, Count: 3}}
					if beforeHands != wantHands {
						t.Fatalf("typed selection=%+v want %+v", beforeHands, wantHands)
					}
					tx++
					if before := readCakeParityFood(t, ctx, actor, tx); before != wantFood {
						t.Fatalf("food before=%+v, want %+v", before, wantFood)
					}
					score := func(name string) int32 {
						return readEndReturnInteger(t, &d, "scoreboard players get @s "+name, "commands.scoreboard.players.get.success")
					}
					if got := score("AttachRed"); got != wantRedUses {
						t.Fatalf("candle use stat before=%d, want %d", got, wantRedUses)
					}
					if got := score("AttachSlices"); got != wantSlices {
						t.Fatalf("cake slice stat before=%d, want %d", got, wantSlices)
					}

					waitNoteUseTicks(&d)
					noteUseFence(t, ctx, actor, "attach-owner-ready-"+lane.name, nil)
					var startingStates []world.Block
					noteUseFence(t, ctx, watcher, "attach-watcher-ready-"+lane.name, func(p conformance.Packet) {
						startingStates = appendNoteUseUpdate(t, startingStates, p, cell)
					})
					if len(startingStates) == 0 || startingStates[len(startingStates)-1] != initial {
						t.Fatalf("watcher did not receive tracked initial %s: %v", plain, startingStates)
					}

					// Click the center of the remaining cake top.
					seq := int32(320 + i)
					var use protocol.Buffer
					use.VarInt(0)
					use.Position(cell[0], cell[1], cell[2])
					use.VarInt(1)
					use.Float(float32(8+lane.bites) / 16)
					use.Float(.5)
					use.Float(.5)
					use.Bool(false)
					use.Bool(false)
					use.VarInt(seq)
					if err := actor.SendPacket(server.IDPlayUseItemOnSB, use.Bytes()); err != nil {
						t.Fatal(err)
					}

					var owner, other cakeParityTrace
					seeOwner := func(p conformance.Packet) { owner.observe(t, p, cell, above) }
					seeOther := func(p conformance.Packet) { other.observe(t, p, cell, above) }
					waitNoteUsePacket(t, ctx, actor, fmt.Sprintf("cake attachment action ACK %d", seq), func(p conformance.Packet) bool {
						seeOwner(p)
						if p.ID != server.IDPlayBlockChangedAck {
							return false
						}
						r := protocol.NewPacketReader(p.Data)
						got, err := r.VarInt()
						if err != nil || got != seq || r.Remaining() != 0 {
							t.Fatalf("wrong action acknowledgment: want %d, received %x", seq, p.Data)
						}
						return true
					})
					from, to := waitNotePlaybackTicks(t, ctx, actor, 4, seeOwner)
					noteUseFence(t, ctx, actor, "attach-owner-after-"+lane.name, seeOwner)
					noteUseFence(t, ctx, watcher, "attach-watcher-after-"+lane.name, seeOther)

					name, property, value := "cake", "bites", bites
					if lane.attaches {
						name, property, value = "red_candle_cake", "lit", "false"
						wantHands[0].Count--
						wantRedUses++
					}
					if lane.eats {
						value = fmt.Sprint(lane.bites + 1)
						wantFood.level += 2
						wantFood.saturation += .4
						wantSlices++
					}
					wantState, ok := world.BlockStateOf(name, map[string]string{property: value})
					if !ok {
						t.Fatalf("missing resulting state %s[%s=%s]", name, property, value)
					}
					live := fmt.Sprintf("minecraft:%s[%s=%s]", name, property, value)
					noteUseCondition(t, &d, "if block "+cakeAttachmentPos(cell)+" "+live+" if block "+cakeAttachmentPos(above)+" minecraft:air")
					tx++
					if got := queryNoteUseHands(t, ctx, actor, tx); got != wantHands {
						t.Errorf("hands after=%+v, want %+v", got, wantHands)
					}
					tx++
					if got := readCakeParityFood(t, ctx, actor, tx); got != wantFood {
						t.Errorf("food after=%+v, want %+v", got, wantFood)
					}
					if got := score("AttachRed"); got != wantRedUses {
						t.Errorf("candle use stat after=%d, want %d", got, wantRedUses)
					}
					if got := score("AttachSlices"); got != wantSlices {
						t.Errorf("cake slice stat after=%d, want %d", got, wantSlices)
					}
					checkCakeAttachmentPackets(t, "owner", owner, wantState, lane.attaches, true, true, lane.eats, wantFood)
					checkCakeAttachmentPackets(t, "watcher", other, wantState, lane.attaches, lane.attaches || lane.eats, false, false, wantFood)
					t.Logf("ack=%d world=%d->%d target=%s hands=%+v food=%+v use_red=%d eat_slices=%d",
						seq, from, to, live, wantHands, wantFood, wantRedUses, wantSlices)
				}) {
					return
				}
			}
		})
	}
}

func cakeAttachmentPos(p [3]int32) string {
	return fmt.Sprintf("%d %d %d", p[0], p[1], p[2])
}

func checkCakeAttachmentPackets(t *testing.T, label string, trace cakeParityTrace, wantState world.Block, attaches, needsTarget, owner, needsVitals bool, wantFood cakeParityFood) {
	t.Helper()
	const attachmentSound = 243 // measured 26.2 registry ID for block.cake.add_candle
	wantSound := notePlaybackSound{id: attachmentSound, source: 4, volume: 1, pitch: 1}
	var sounds, updates int
	for _, receipt := range trace.target {
		switch receipt.id {
		case server.LatestVersion().IDs.PlaySound:
			sounds++
			if !attaches || receipt.sound != wantSound {
				t.Errorf("%s attachment sound=%+v, expected=%t sound=%+v", label, receipt.sound, attaches, wantSound)
			}
		case server.IDPlayBlockUpdateCB:
			updates++
			if receipt.state != wantState || (attaches && sounds != 1) {
				t.Errorf("%s wrong target or sound order: state=%d want=%d packets=%+v", label, receipt.state, wantState, trace.target)
			}
		default:
			t.Errorf("%s unexpected target packet %+v", label, receipt)
		}
	}
	wantSounds := 0
	if attaches {
		wantSounds = 1
	}
	// The owner can receive both a prediction correction and tracked
	// update for the same state. The separate watcher has no prediction.
	if sounds != wantSounds || (updates > 0) != needsTarget || (len(trace.upper) > 0) != owner {
		t.Errorf("%s sounds=%d target updates=%d upper updates=%d, want sounds=%d target=%t upper=%t",
			label, sounds, updates, len(trace.upper), wantSounds, needsTarget, owner)
	}
	for _, state := range trace.upper {
		if state != world.Air {
			t.Errorf("%s upper state=%d, want air", label, state)
		}
	}
	if len(trace.drops) != 0 {
		t.Errorf("%s cake attachment or bite spawned item entities: %v", label, trace.drops)
	}
	if (len(trace.vitals) > 0) != needsVitals {
		t.Errorf("%s Set Health=%+v, expected=%t", label, trace.vitals, needsVitals)
	}
	for _, actual := range trace.vitals {
		want := cakeParityVitals{health: 20, food: wantFood.level, saturation: wantFood.saturation}
		if actual != want {
			t.Errorf("%s Set Health=%+v, want %+v", label, actual, want)
		}
	}
}
