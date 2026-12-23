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

// A torch breaks immediately in either mode. No timed mining progress
// or client finish packet is needed to distinguish an accepted start.
func TestDigInteractionRangeWireParity(t *testing.T) {
	const name = "DigRange"
	targets := requireBlackboxFiles(t, map[string]string{"view-distance": "2", "simulation-distance": "2"},
		map[string]string{"ops.json": opsJSONFor(name)}, nil)
	defer targets.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
			defer cancel()
			c := compactSaveOpen(t, ctx, host.addr, 776, name)
			d := movingBorderDriver{t: t, ctx: ctx, client: c}
			placeNoteUsePlayer(t, ctx, c, [3]float64{0.5, -60, 0.5})
			movingBorderReply(t, d.command("tick freeze"), "commands.tick.status.frozen")
			movingBorderReply(t, d.command("fill 3 -60 0 9 -60 0 dirt"), "commands.fill.success")
			age := d.age()
			torch, ok := world.BlockStateOf("torch", nil)
			if !ok {
				t.Fatal("missing torch state")
			}
			var seq int32 = 950
			for _, mode := range []string{"creative", "survival"} {
				if mode == "survival" {
					movingBorderReply(t, d.command("gamemode survival"), "commands.gamemode.success.self")
				}
				noteUseCondition(t, &d, "if entity @s[gamemode="+mode+"]")
				if hands := queryNoteUseHands(t, ctx, c, seq); hands != [2]noteUseStack{} {
					t.Fatalf("unexpected equipment %v", hands)
				}
				for _, tc := range []struct {
					x     int32
					base  string
					allow bool
				}{
					{3, "0", false}, {3, "4.5", true}, {6, "4", false}, {6, "4.0001", mode == "creative"},
					{6, "4.5", mode == "creative"}, {6, "4.5001", true}, {9, "4.5", false}, {9, "8", true},
				} {
					seq++
					movingBorderReply(t, d.command("attribute @s minecraft:block_interaction_range base set "+tc.base), "commands.attribute.base_value.set.success")
					pos := [3]int32{tc.x, -59, 0}
					coord := fmt.Sprintf("%d -59 0", tc.x)
					d.command("setblock " + coord + " air")
					if err := c.Command("setblock " + coord + " torch"); err != nil {
						t.Fatal(err)
					}
					waitNoteUsePacket(t, ctx, c, "installed torch", func(p conformance.Packet) bool {
						return slices.Contains(appendNoteUseUpdate(t, nil, p, pos), torch)
					})
					noteUseCondition(t, &d, "if block "+coord+" torch")
					noteUseCondition(t, &d, "if entity @s[x=0.5,y=-60,z=0.5,distance=..0.001]")
					var request protocol.Buffer
					request.VarInt(0)
					request.Position(tc.x, -59, 0)
					request.Byte(1)
					request.VarInt(seq)
					sendChatWirePacket(t, c, server.IDPlayPlayerActionSB, request.Bytes())
					var updates []world.Block
					var acks int
					observe := func(p conformance.Packet) {
						updates = appendNoteUseUpdate(t, updates, p, pos)
						if p.ID == server.IDPlayBlockChangedAck {
							acks++
							if !bytes.Equal(p.Data, protocol.AppendVarInt(nil, seq)) {
								t.Fatalf("ack %x, want sequence %d", p.Data, seq)
							}
						}
					}
					waitNoteUsePacket(t, ctx, c, "dig ack", func(p conformance.Packet) bool { observe(p); return acks == 1 })
					marker := fmt.Sprintf("dig-receipt-%d", seq)
					want := "torch"
					var changes []world.Block
					if tc.allow {
						want = "air"
						changes = []world.Block{world.Air}
					}
					if err := c.Command(fmt.Sprintf("execute if block %s %s run tellraw @s %q", coord, want, marker)); err != nil {
						t.Fatal(err)
					}
					var matched bool
					noteUseFence(t, ctx, c, marker+"-done", func(p conformance.Packet) {
						observe(p)
						matched = matched || compactSaveLiteralToken(p, marker)
					})
					t.Logf("%s base=%s x=%d seq=%d want=%s matched=%t updates=%v", mode, tc.base, tc.x, seq, want, matched, updates)
					if !matched || acks != 1 || !slices.Equal(changes, updates) {
						t.Errorf("%s base=%s x=%d want %s and %v, got %d acks and %v", mode, tc.base, tc.x, want, changes, acks, updates)
					}
				}
			}
			d.expectAge(age)
		})
	}
}
