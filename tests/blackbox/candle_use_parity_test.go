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

// TestCandleUseParity checks direct use of supported regular candles,
// including both named hands, item-use fallback and observer packets.
func TestCandleUseParity(t *testing.T) {
	const actorName, watcherName = "CandleUseActor", "CandleUseWatch"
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
			for i, lane := range []struct {
				name, main                string
				lit, extinguishes, places bool
				hand                      int32
			}{
				{name: "lit_empty_main", main: "air", lit: true, extinguishes: true},
				{name: "unlit_empty_main", main: "air"},
				{name: "lit_stick_main", main: "stick", lit: true},
				{name: "lit_placeable_main", main: "cobblestone", lit: true, places: true},
				{name: "lit_empty_offhand", main: "air", lit: true, extinguishes: true, hand: 1},
			} {
				if !t.Run(lane.name, func(t *testing.T) {
					d.t = t
					cell := [3]int32{int32(5 + i), 162, 7}
					pos := fmt.Sprintf("%d %d %d", cell[0], cell[1], cell[2])
					below := fmt.Sprintf("%d %d %d", cell[0], cell[1]-1, cell[2])
					above := fmt.Sprintf("%d %d %d", cell[0], cell[1]+1, cell[2])
					initial := fmt.Sprintf("minecraft:red_candle[candles=2,lit=%t,waterlogged=false]", lane.lit)
					movingBorderReply(t, d.command("setblock "+pos+" "+initial), "commands.setblock.success")
					install := "item replace entity @s weapon.mainhand with minecraft:" + lane.main
					wantHands := [2]noteUseStack{}
					if lane.main != "air" {
						install += " 3"
						wantHands[0] = noteUseStack{Item: "minecraft:" + lane.main, Count: 3}
					}
					movingBorderReply(t, d.command(install), "commands.item.entity.set.success.single")
					noteUseCondition(t, &d, "if block "+pos+" "+initial+" if block "+below+" minecraft:dirt if block "+above+" minecraft:air")
					tx := int32(940 + i*2)
					hands := queryNoteUseHands(t, ctx, actor, tx)
					if hands != wantHands {
						t.Fatalf("held setup=%+v, want %+v", hands, wantHands)
					}

					waitNoteUseTicks(&d)
					noteUseFence(t, ctx, actor, "candle-owner-ready-"+lane.name, nil)
					noteUseFence(t, ctx, watcher, "candle-watcher-ready-"+lane.name, nil)

					seq := int32(240 + i)
					var use protocol.Buffer
					use.VarInt(lane.hand)
					use.Position(cell[0], cell[1], cell[2])
					use.VarInt(1)
					use.Float(0.5)
					use.Float(0.375)
					use.Float(0.5)
					use.Bool(false)
					use.Bool(false)
					use.VarInt(seq)
					if err := actor.SendPacket(server.IDPlayUseItemOnSB, use.Bytes()); err != nil {
						t.Fatal(err)
					}

					var owner, other candleParityTrace
					seeOwner := func(p conformance.Packet) { owner.observe(t, p, cell) }
					seeOther := func(p conformance.Packet) { other.observe(t, p, cell) }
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
					noteUseFence(t, ctx, watcher, "candle-watcher-after-"+lane.name, seeOther)

					lit := lane.lit && !lane.extinguishes
					wantCandle := fmt.Sprintf("minecraft:red_candle[candles=2,lit=%t,waterlogged=false]", lit)
					wantAbove := "air"
					wantAfter := wantHands
					if lane.places {
						wantAbove = "cobblestone"
						wantAfter[0].Count--
					}
					noteUseCondition(t, &d, "if block "+pos+" "+wantCandle+" if block "+above+" minecraft:"+wantAbove)
					if after := queryNoteUseHands(t, ctx, actor, tx+1); after != wantAfter {
						t.Errorf("held after=%+v, want %+v", after, wantAfter)
					}
					candleState, ok := world.BlockStateOf("red_candle", map[string]string{
						"candles": "2", "lit": fmt.Sprint(lit), "waterlogged": "false",
					})
					if !ok {
						t.Fatalf("missing state %s", wantCandle)
					}
					aboveState := world.BlockStateMust(wantAbove)
					owner.check(t, "owner", candleState, aboveState, lane.extinguishes, true, true)
					other.check(t, "watcher", candleState, aboveState, lane.extinguishes, lane.extinguishes, lane.places)
					t.Logf("ack=%d world=%d->%d candle lit=%t candles=2 above=%s extinguished=%t",
						seq, from, to, lit, wantAbove, lane.extinguishes)
				}) {
					return
				}
			}
		})
	}
}

type candleParityTrace struct {
	target []notePlaybackReceipt
	upper  []world.Block
}

func (w *candleParityTrace) observe(t *testing.T, p conformance.Packet, pos [3]int32) {
	t.Helper()
	w.target = appendNotePlaybackReceipt(t, w.target, p, pos)
	w.upper = appendNoteUseUpdate(t, w.upper, p, [3]int32{pos[0], pos[1] + 1, pos[2]})
	if p.ID == server.LatestVersion().IDs.PlayLevelParticles && candleParityParticleAt(t, p.Data, pos) {
		t.Errorf("unexpected candle Level Particles at %v: %x", pos, p.Data)
	}
}

func (w *candleParityTrace) check(t *testing.T, label string, candle, above world.Block, extinguishes, needsCandle, needsAbove bool) {
	t.Helper()
	const extinguishSound = 274 // measured 26.2 registered sound ID
	wantSound := notePlaybackSound{id: extinguishSound, source: 4, volume: 1, pitch: 1}
	var sounds, stateUpdates int
	for _, receipt := range w.target {
		switch receipt.id {
		case server.LatestVersion().IDs.PlaySound:
			sounds++
			if receipt.sound != wantSound || !extinguishes {
				t.Errorf("%s unexpected candle sound %+v", label, receipt.sound)
			}
		case server.IDPlayBlockUpdateCB:
			stateUpdates++
			if receipt.state != candle {
				t.Errorf("%s candle state %d, want %d", label, receipt.state, candle)
			}
			if extinguishes && sounds != 1 {
				t.Errorf("%s received changed candle state before its sound: %+v", label, w.target)
			}
		default:
			t.Errorf("%s unexpected candle packet %+v", label, receipt)
		}
	}
	wantSounds := 0
	if extinguishes {
		wantSounds = 1
	}
	if sounds != wantSounds || (stateUpdates > 0) != needsCandle || (len(w.upper) > 0) != needsAbove {
		t.Errorf("%s sound=%d candle updates=%d neighbor updates=%d, want sound=%d candle update=%t neighbor update=%t",
			label, sounds, stateUpdates, len(w.upper), wantSounds, needsCandle, needsAbove)
	}
	for _, state := range w.upper {
		if state != above {
			t.Errorf("%s above state %d, want %d", label, state, above)
		}
	}
}

func candleParityParticleAt(t *testing.T, data []byte, pos [3]int32) bool {
	t.Helper()
	r := protocol.NewPacketReader(data)
	_, a := r.Bool()
	_, b := r.Bool()
	x, c := r.Double()
	y, d := r.Double()
	z, e := r.Double()
	if a != nil || b != nil || c != nil || d != nil || e != nil {
		t.Fatalf("malformed Level Particles header %x", data)
	}
	return x >= float64(pos[0]) && x < float64(pos[0]+1) &&
		y >= float64(pos[1]) && y < float64(pos[1]+2) &&
		z >= float64(pos[2]) && z < float64(pos[2]+1)
}
