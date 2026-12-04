//go:build blackbox

package blackbox

import (
	"bytes"
	"context"
	"fmt"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

// TestCandleCakeUseParity measures the separate candle hit and first cake
// bite through exact state, inventory, food and both Play streams.
func TestCandleCakeUseParity(t *testing.T) {
	const actorName, watcherName = "CandleCakeActor", "CandleCakeWatch"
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
				name, main                string
				upper, eats, extinguishes bool
			}{
				{name: "full_lower_empty", main: "air"},
				{name: "hungry_upper_empty", main: "air", upper: true, extinguishes: true},
				{name: "hungry_lower_empty", main: "air", eats: true},
				{name: "hungry_upper_stick", main: "stick", upper: true, eats: true},
				{name: "hungry_upper_placeable", main: "cobblestone", upper: true, eats: true},
			} {
				if !t.Run(lane.name, func(t *testing.T) {
					d.t = t
					cell := [3]int32{int32(5 + i), 162, 7}
					// The upper hit uses the candle top. The lower hit faces
					// the cake's south edge at a quarter-block height.
					face, hit := int32(3), [3]float32{0.5, 0.25, 0.9375}
					neighbor := [3]int32{cell[0], cell[1], cell[2] + 1}
					if lane.upper {
						face, hit = 1, [3]float32{0.5, 0.875, 0.5}
						neighbor = [3]int32{cell[0], cell[1] + 1, cell[2]}
					}

					if i == 1 {
						wantFood = cakeParityFood{level: 11, exhaustion: 4}
						prepareCakeParityHunger(t, ctx, &d, &tx, wantFood)
					}
					coords := fmt.Sprintf("%d %d %d", cell[0], cell[1], cell[2])
					pastFace := fmt.Sprintf("%d %d %d", neighbor[0], neighbor[1], neighbor[2])
					support := fmt.Sprintf("%d %d %d", cell[0], cell[1]-1, cell[2])
					const initial = "minecraft:red_candle_cake[lit=true]"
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
						t.Fatalf("initial cake slice score=%d, want %d", before, wantSlices)
					}

					waitNoteUseTicks(&d)
					noteUseFence(t, ctx, actor, "cake-owner-ready-"+lane.name, nil)
					noteUseFence(t, ctx, watcher, "cake-watcher-ready-"+lane.name, nil)

					seq := int32(270 + i)
					var use protocol.Buffer
					use.VarInt(0)
					use.Position(cell[0], cell[1], cell[2])
					use.VarInt(face)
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

					wantName, wantProp, wantValue := "red_candle_cake", "lit", "true"
					if lane.extinguishes {
						wantValue = "false"
					}
					if lane.eats {
						wantName, wantProp, wantValue = "cake", "bites", "1"
						wantFood.level += 2
						wantFood.saturation += 0.4
						wantSlices++
					}
					noteUseCondition(t, &d, fmt.Sprintf("if block %s minecraft:%s[%s=%s] if block %s minecraft:air",
						coords, wantName, wantProp, wantValue, pastFace))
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
					wantBlock, ok := world.BlockStateOf(wantName, map[string]string{wantProp: wantValue})
					if !ok {
						t.Fatalf("missing state %s[%s=%s]", wantName, wantProp, wantValue)
					}
					owner.check(t, "owner", wantBlock, lane.eats, lane.extinguishes, true, wantFood)
					other.check(t, "watcher", wantBlock, lane.eats, lane.extinguishes, false, wantFood)
					if lane.eats {
						if owner.drops[0] != other.drops[0] {
							t.Fatalf("owner and watcher item IDs differ: %v vs %v", owner.drops, other.drops)
						}
						tx++
						id := owner.drops[0]
						value := queryCakeParityTag(t, ctx, actor, tx, id)
						item, _ := value["Item"].(map[string]any)
						count := item["count"]
						if item["id"] != "minecraft:red_candle" || (count != nil && count != int32(1)) {
							t.Fatalf("drop entity %d has typed Item %#v, want one red candle", id, item)
						}
					}
					t.Logf("ack=%d world=%d->%d state=%s[%s=%s] food=%+v slices=%d drops=%v",
						seq, from, to, wantName, wantProp, wantValue, wantFood, wantSlices, owner.drops)
				}) {
					return
				}
			}
		})
	}
}

type cakeParityFood struct {
	level                  int32
	saturation, exhaustion float32
	hunger                 bool
}

func readCakeParityFood(t *testing.T, ctx context.Context, c *conformance.PlayClient, tx int32) cakeParityFood {
	t.Helper()
	root := queryCakeParityTag(t, ctx, c, tx, c.EntityID)
	level, l := root["foodLevel"].(int32)
	saturation, s := root["foodSaturationLevel"].(float32)
	exhaustion, e := root["foodExhaustionLevel"].(float32)
	if !l || !s || !e {
		t.Fatalf("food tags were not TAG_Int/TAG_Float/TAG_Float: %#v/%#v/%#v", root["foodLevel"], root["foodSaturationLevel"], root["foodExhaustionLevel"])
	}
	pools := cakeParityFood{level: level, saturation: saturation, exhaustion: exhaustion}
	if list, ok := root["active_effects"].(nbt.List); ok {
		for _, item := range list.Items {
			if effect, ok := item.(map[string]any); ok && effect["id"] == "minecraft:hunger" {
				pools.hunger = true
			}
		}
	}
	return pools
}

func prepareCakeParityHunger(t *testing.T, ctx context.Context, d *movingBorderDriver, tx *int32, want cakeParityFood) {
	t.Helper()
	movingBorderReply(t, d.command("effect give @s minecraft:hunger 3 199 true"), "commands.effect.give.success.single")
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		*tx = *tx + 1
		pools := readCakeParityFood(t, ctx, d.client, *tx)
		if pools == want {
			t.Logf("depleted food and cleared Hunger before hungry actions: %+v", pools)
			return
		}
		time.Sleep(40 * time.Millisecond)
	}
	t.Fatalf("finite Hunger did not settle to %+v", want)
}

func queryCakeParityTag(t *testing.T, ctx context.Context, c *conformance.PlayClient, tx, eid int32) map[string]any {
	t.Helper()
	var query protocol.Buffer
	query.VarInt(tx)
	query.VarInt(eid)
	if err := c.SendPacket(server.IDPlayEntityTagQuerySB, query.Bytes()); err != nil {
		t.Fatal(err)
	}
	p := waitNoteUsePacket(t, ctx, c, fmt.Sprintf("tag query %d for entity %d", tx, eid), func(p conformance.Packet) bool {
		return p.ID == server.IDPlayTagQueryCB
	})
	r := bytes.NewReader(p.Data)
	got, txErr := protocol.ReadVarInt(r)
	value, tagErr := nbt.ReadUnnamed(r)
	root, ok := value.(map[string]any)
	if txErr != nil || tagErr != nil || got != tx || !ok || r.Len() != 0 {
		t.Fatalf("tag query %d for entity %d: reply=%d value=%T remaining=%d errors=%v/%v", tx, eid, got, value, r.Len(), txErr, tagErr)
	}
	return root
}

type cakeParityVitals struct {
	health, saturation float32
	food               int32
}

type cakeParityTrace struct {
	candleParityTrace
	drops    []int32
	lateDrop bool
	vitals   []cakeParityVitals
}

func (w *cakeParityTrace) observe(t *testing.T, p conformance.Packet, cell, pastFace [3]int32) {
	t.Helper()
	w.target = appendNotePlaybackReceipt(t, w.target, p, cell)
	w.upper = appendNoteUseUpdate(t, w.upper, p, pastFace)
	if p.ID == server.LatestVersion().IDs.PlayLevelParticles && candleParityParticleAt(t, p.Data, cell) {
		t.Errorf("unexpected candle cake Level Particles at %v: %x", cell, p.Data)
	}
	r := protocol.NewPacketReader(p.Data)
	switch p.ID {
	case server.IDPlaySetHealth:
		health, a := r.Float()
		food, b := r.VarInt()
		saturation, c := r.Float()
		if a != nil || b != nil || c != nil || r.Remaining() != 0 {
			t.Fatalf("malformed Set Health %x", p.Data)
		}
		w.vitals = append(w.vitals, cakeParityVitals{health: health, food: food, saturation: saturation})
	case server.IDPlaySpawnEntity:
		id, idErr := r.VarInt()
		_, uuidErr := r.UUID()
		kind, kindErr := r.VarInt()
		item, _ := server.EntityTypeID("item")
		if idErr != nil || uuidErr != nil || kindErr != nil || kind != item {
			return
		}
		x, a := r.Double()
		y, b := r.Double()
		z, c := r.Double()
		if a != nil || b != nil || c != nil {
			t.Fatalf("malformed item Add Entity %x", p.Data)
		}
		if x >= float64(cell[0]) && x < float64(cell[0]+1) &&
			y >= float64(cell[1])-0.25 && y < float64(cell[1]+2) &&
			z >= float64(cell[2]) && z < float64(cell[2]+1) {
			w.drops = append(w.drops, id)
			for _, receipt := range w.target {
				w.lateDrop = w.lateDrop || receipt.id == server.IDPlayBlockUpdateCB
			}
		}
	}
}

func (w *cakeParityTrace) check(t *testing.T, label string, state world.Block, eats, extinguishes, owner bool, food cakeParityFood) {
	t.Helper()
	w.candleParityTrace.check(t, label, state, world.Air, extinguishes, owner || extinguishes || eats, owner)
	wantDrops := 0
	if eats {
		wantDrops = 1
	}
	if len(w.drops) != wantDrops || w.lateDrop {
		t.Fatalf("%s drops=%v after block update=%t, want %d item(s) before the block update", label, w.drops, w.lateDrop, wantDrops)
	}
	if (len(w.vitals) > 0) != (owner && eats) {
		t.Errorf("%s Set Health=%+v, want an actor food update only after a bite", label, w.vitals)
	}
	for _, receipt := range w.vitals {
		want := cakeParityVitals{health: 20, food: food.level, saturation: food.saturation}
		if receipt != want {
			t.Errorf("%s Set Health=%+v, want %+v", label, receipt, want)
		}
	}
}
