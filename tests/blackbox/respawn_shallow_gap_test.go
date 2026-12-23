//go:build blackbox

package blackbox

import (
	"bytes"
	"reflect"
	"slices"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// The forced spawn leaves the feet 0.1 above a full support block. The client
// never changes its coordinates, so each downward contact repeats at that gap.
func TestRespawnShallowGapParity(t *testing.T) {
	const name = "GapReturn"
	withRespawnPeers(t, name, "GapWitness", func(a, w *entityReachProbe, p *respawnGraceProbe) {
		t, c := p.t, p.c
		movingBorderReply(t, w.command("setblock 8 -61 3 minecraft:stone"), "commands.setblock.success")
		movingBorderReply(t, w.command("execute if block 8 -61 3 minecraft:stone"), "commands.execute.conditional.pass")
		movingBorderReply(t, w.command("tick rate 5"), "commands.tick.rate.success")
		pose := [3]float64{8.5, -59.9, 3.5}
		pos := nbt.List{Elem: nbt.TagDouble, Items: []any{pose[0], pose[1], pose[2]}}
		const down = -0.0784000015258789
		const falling = -0.1552320045166016
		for _, tc := range []struct {
			label  string
			report int32
		}{
			{"quiet", 0}, {"loaded", 0}, {"even", 8}, {"odd", 9}, {"survival", 8},
		} {
			mode := byte(server.GameModeCreative)
			if tc.label == "survival" {
				mode = server.GameModeSurvival
				movingBorderReply(t, w.command("gamemode survival "+name), "commands.gamemode.success.other")
			}
			a.query(c.EntityID, p.observe)
			end := p.frame + 3
			p.wait("old body", func(conformance.Packet) bool { return p.frame >= end })
			var wf int32
			var replacements int
			var frames []int32
			watch := func(pk conformance.Packet) {
				r := protocol.NewPacketReader(pk.Data)
				switch pk.ID {
				case server.IDPlayUpdateScore:
					who, x := r.String()
					obj, y := r.String()
					score, z := r.VarInt()
					if x != nil || y != nil || z != nil {
						t.Fatal("invalid clock")
					}
					if who == name && obj == frozenGateObjective {
						if wf != 0 && score != wf+1 {
							t.Fatalf("observer score %d after %d", score, wf)
						}
						wf = score
					}
				case server.IDPlaySpawnEntity:
					id, err := r.VarInt()
					if err != nil {
						t.Fatal(err)
					}
					if id == c.EntityID {
						replacements++
						if wf != p.respawnFrame {
							t.Fatalf("%s observer spawn frame %d want %d", tc.label, wf, p.respawnFrame)
						}
					}
				case server.IDPlayEntityTeleportCB:
					id, err := r.VarInt()
					if err != nil {
						t.Fatal(err)
					}
					if id != c.EntityID {
						return
					}
					var expected protocol.Buffer
					expected.VarInt(c.EntityID)
					for _, v := range pose {
						expected.Double(v)
					}
					expected.Double(0)
					expected.Double(falling)
					expected.Double(0)
					expected.Float(170)
					expected.Float(0)
					expected.Bool(len(frames) == 0)
					if !bytes.Equal(pk.Data, expected.Bytes()) {
						t.Errorf("%s observer position %x want %x", tc.label, pk.Data, expected.Bytes())
					}
					frames = append(frames, wf-p.respawnFrame)
				}
			}
			w.query(c.EntityID, func(pk conformance.Packet) {
				if pk.ID == server.IDPlayUpdateScore {
					watch(pk)
				}
			})
			p.respawnInMode(tc.label, pose, mode)
			if tc.label != "quiet" {
				sendChatWirePacket(t, c, server.IDPlayPlayerLoadedSB, nil)
			}
			for i := int32(2); i <= 12; i++ {
				if p.frame < p.respawnFrame+i {
					p.wait("replacement player frame", func(conformance.Packet) bool { return p.frame >= p.respawnFrame+i })
				}
				if i == tc.report {
					sendChatWirePacket(t, c, server.IDPlayMoveStatusSB, []byte{1})
				}
				tag := a.query(c.EntityID, p.observe)
				if p.frame != p.respawnFrame+i {
					t.Fatalf("%s query landed at %d want %d", tc.label, p.frame-p.respawnFrame, i)
				}
				ground, vy := int8(0), falling
				if i%2 == 1 {
					ground, vy = 1, down
				}
				if i == tc.report {
					ground = 1
				}
				motion := playerJumpNBTMotion(t, tag)
				if !reflect.DeepEqual(tag["Pos"], pos) || tag["OnGround"] != ground || motion != [3]float64{0, vy, 0} || tag["fall_distance"] != float64(0) || tag["Health"] != float32(20) {
					t.Errorf("%s frame %d Pos=%v OnGround=%v Motion=%v fall=%v health=%v want %v ground %d Y velocity %.17g", tc.label, i, tag["Pos"], tag["OnGround"], motion, tag["fall_distance"], tag["Health"], pose, ground, vy)
				}
			}
			w.query(c.EntityID, watch)
			if replacements != 1 {
				t.Fatalf("%s observer saw %d replacement spawns", tc.label, replacements)
			}
			var want []int32
			if tc.report == 8 {
				want = []int32{8, 10}
			}
			if !slices.Equal(frames, want) || wf-p.respawnFrame < 12 {
				t.Errorf("%s observer through %d saw positions %v want %v", tc.label, wf-p.respawnFrame, frames, want)
			}
			if tc.label == "quiet" {
				sendChatWirePacket(t, c, server.IDPlayPlayerLoadedSB, nil)
			}
		}
	})
}
