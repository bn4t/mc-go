//go:build blackbox

package blackbox

import (
	"bytes"
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

func TestWorldBorderBlockActionParity(t *testing.T) {
	const name = "BorderBuilder"
	targets := requireBlackboxFiles(t,
		map[string]string{"view-distance": "2", "simulation-distance": "2"},
		map[string]string{"ops.json": opsJSONFor(name)}, nil)
	defer targets.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
			defer cancel()
			c := compactSaveOpen(t, ctx, host.addr, 776, name)
			d := movingBorderDriver{t: t, ctx: ctx, client: c}
			placeNoteUsePlayer(t, ctx, c, [3]float64{0.5, -60, 0.5})
			noteUseCondition(t, &d, "if entity @s[gamemode=creative]")
			movingBorderReply(t, d.command("fill 0 -61 0 4 -61 2 minecraft:dirt"), "commands.fill.success")
			movingBorderReply(t, d.command("tick freeze"), "commands.tick.status.frozen")
			if hands := queryNoteUseHands(t, ctx, c, 441); hands != [2]noteUseStack{} {
				t.Fatalf("expected empty hands, got %v", hands)
			}

			const initial = "minecraft:note_block[instrument=harp,note=0,powered=false]"
			const tuned = "minecraft:note_block[instrument=harp,note=1,powered=false]"
			note, ok := world.BlockStateOf("note_block", map[string]string{"instrument": "harp", "note": "0", "powered": "false"})
			if !ok {
				t.Fatal("missing initial note state")
			}
			nextNote, ok := world.WithProperty(note, "note", "1")
			if !ok {
				t.Fatal("missing tuned note state")
			}
			blockUpdate := func(y int32, state world.Block) []byte {
				var b protocol.Buffer
				b.Position(3, y, 0)
				b.VarInt(int32(state))
				return b.Bytes()
			}
			unchanged := blockUpdate(-60, note)
			changed := blockUpdate(-60, nextNote)
			above := blockUpdate(-59, world.Air)
			var seq int32 = 500
			check := func(label string, allow bool) {
				t.Helper()
				for _, request := range []struct {
					name      string
					id, field int32
					inside    string
				}{
					{"use", server.IDPlayUseItemOnSB, 0, tuned},
					{"start", server.IDPlayPlayerActionSB, 0, "minecraft:air"},
					{"finish", server.IDPlayPlayerActionSB, 2, initial},
				} {
					d.command("setblock 3 -60 0 air")
					// Command feedback can precede the world update. Drain the
					// setup state before counting prediction corrections.
					if err := c.Command("setblock 3 -60 0 " + initial); err != nil {
						t.Fatal(err)
					}
					waitNoteUsePacket(t, ctx, c, "initial note block", func(p conformance.Packet) bool {
						return slices.Contains(appendNoteUseUpdate(t, nil, p, [3]int32{3, -60, 0}), note)
					})
					noteUseCondition(t, &d, "if block 3 -60 0 "+initial)
					noteUseCondition(t, &d, "if block 3 -59 0 air")
					seq++
					var action, ack protocol.Buffer
					action.VarInt(request.field) // Hand or destroy action.
					action.Position(3, -60, 0)
					action.Byte(1) // Top face.
					if request.id == server.IDPlayUseItemOnSB {
						action.Float(0.5)
						action.Float(1)
						action.Float(0.5)
						action.Bool(false)
						action.Bool(false)
					}
					action.VarInt(seq)
					ack.VarInt(seq)
					sendChatWirePacket(t, c, request.id, action.Bytes())
					var corrections [][]byte
					observe := func(p conformance.Packet) {
						if p.ID == server.IDPlayBlockUpdateCB {
							corrections = append(corrections, bytes.Clone(p.Data))
						}
					}
					reply := waitNoteUsePacket(t, ctx, c, label, func(p conformance.Packet) bool {
						observe(p)
						return p.ID == server.IDPlayBlockChangedAck
					})
					if !bytes.Equal(reply.Data, ack.Bytes()) {
						t.Fatalf("ack %x, want %d", reply.Data, seq)
					}
					throughAck := len(corrections)
					want := request.inside
					if !allow {
						want = initial
					}
					marker := fmt.Sprintf("block-state-%d", seq)
					if err := c.Command(fmt.Sprintf("execute if block 3 -60 0 %s run tellraw @s %q", want, marker)); err != nil {
						t.Fatal(err)
					}
					var matched bool
					noteUseFence(t, ctx, c, marker+"-done", func(p conformance.Packet) {
						observe(p)
						matched = matched || compactSaveLiteralToken(p, marker)
					})
					t.Logf("%s %s seq=%d expected=%s matched=%t beforeAck=%d corrections=%x", label, request.name, seq, want, matched, throughAck, corrections)
					if !matched {
						t.Errorf("%s %s missing %s", label, request.name, want)
					}
					var expected [][]byte
					switch request.name {
					case "use":
						expected = [][]byte{unchanged, above}
						if allow {
							// The actor gets the clicked and adjacent predictions
							// before the ordinary broadcast of the tuned state.
							expected = [][]byte{changed, above, changed}
						}
					case "start":
						expected = [][]byte{unchanged}
						if allow {
							expected = [][]byte{blockUpdate(-60, world.Air)}
						}
					case "finish":
						// No block change or prediction correction.
					}
					if throughAck != len(expected) || !slices.EqualFunc(corrections, expected, bytes.Equal) {
						t.Errorf("%s %s expected updates %x before ack, got %x (%d before ack)", label, request.name, expected, corrections, throughAck)
					}
				}
			}
			movingBorderReply(t, d.command("worldborder set 6"), "commands.worldborder.set.immediate")
			check("east edge", false)
			age := d.age()
			movingBorderUpdate(t, d.command("worldborder set 10 4t"), borderLerpState{6, 10, 4})
			d.step(age, 1)
			check("grow tick 1", false)
			d.step(age+1, 1)
			check("grow tick 2", true)
			d.step(age+2, 2)
			movingBorderUpdate(t, d.command("worldborder set 2 4t"), borderLerpState{10, 2, 4})
			d.step(age+4, 2)
			check("shrink tick 2", true)
			d.step(age+6, 1)
			check("shrink tick 3", false)
		})
	}
}
