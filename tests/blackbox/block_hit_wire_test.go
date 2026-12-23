//go:build blackbox

package blackbox

import (
	"bytes"
	"context"
	"fmt"
	"math"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

func TestBlockHitWireParity(t *testing.T) {
	const name = "BlockHit"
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
			noteUseCondition(t, &d, "if entity @s[gamemode=creative]")
			if hands := queryNoteUseHands(t, ctx, c, 553); hands != [2]noteUseStack{} {
				t.Fatalf("hands=%v", hands)
			}
			movingBorderReply(t, d.command("fill 3 -60 0 6 -60 0 dirt"), "commands.fill.success")
			var seq int32 = 800
			check := func(label string, x int32, hit [3]float32, allow bool) {
				t.Helper()
				pos := [3]int32{x, -59, 0}
				above := [3]int32{x, -58, 0}
				coord := fmt.Sprintf("%d -59 0 ", x)
				const state = "minecraft:note_block[instrument=harp,note=%d,powered=false]"
				d.command("setblock " + coord + "air")
				if err := c.Command("setblock " + coord + fmt.Sprintf(state, 0)); err != nil {
					t.Fatal(err)
				}
				initial := notePlaybackState(t, "harp", 0)
				waitNoteUsePacket(t, ctx, c, "initial note", func(p conformance.Packet) bool {
					return slices.Contains(appendNoteUseUpdate(t, nil, p, pos), initial)
				})
				noteUseCondition(t, &d, "if block "+coord+fmt.Sprintf(state, 0))
				noteUseCondition(t, &d, fmt.Sprintf("if block %d -58 0 air", x))
				seq++
				var clicked, neighbor []world.Block
				var acks int
				observe := func(p conformance.Packet) {
					clicked = appendNoteUseUpdate(t, clicked, p, pos)
					neighbor = appendNoteUseUpdate(t, neighbor, p, above)
					if p.ID == server.IDPlayBlockChangedAck {
						acks++
						if !bytes.Equal(p.Data, protocol.AppendVarInt(nil, seq)) {
							t.Fatalf("%s ack %x, want %d", label, p.Data, seq)
						}
					}
				}
				sendHeldNoteHeadUse(t, ctx, c, pos, 1, hit, seq, observe)
				want := 0
				var target, face []world.Block
				if allow {
					want = 1
					next := notePlaybackState(t, "harp", want)
					target = []world.Block{next, next}
					face = []world.Block{world.Air}
				}
				marker := fmt.Sprintf("hit-%d", seq)
				if err := c.Command(fmt.Sprintf("execute if block %s%s run tellraw @s %q", coord, fmt.Sprintf(state, want), marker)); err != nil {
					t.Fatal(err)
				}
				var matched bool
				noteUseFence(t, ctx, c, marker+"-done", func(p conformance.Packet) {
					observe(p)
					matched = matched || compactSaveLiteralToken(p, marker)
				})
				t.Logf("%s x=%d hit=%v seq=%d matched=%t target=%v above=%v", label, x, hit, seq, matched, clicked, neighbor)
				if !matched || acks != 1 || !slices.Equal(target, clicked) || !slices.Equal(face, neighbor) {
					t.Errorf("%s want note %d, updates %v / %v, got %d acks", label, want, target, face, acks)
				}
			}
			center := [3]float32{0.5, 1, 0.5}
			low := math.Nextafter32(-0.5, -1)
			for axis := range 3 {
				for _, tc := range []struct {
					value float32
					allow bool
				}{
					{low, true}, {math.Nextafter32(low, -1), false},
					{1.5, true}, {math.Nextafter32(1.5, 2), false},
					{float32(math.NaN()), false}, {float32(math.Inf(-1)), false},
				} {
					hit := center
					hit[axis] = tc.value
					check(fmt.Sprintf("axis %d offset %g", axis, tc.value), 3, hit, tc.allow)
				}
			}
			// The player's eyes are inside the block's vertical span. The
			// nearest face is exactly 5.5 blocks away on the X axis.
			setRange := func(base string) {
				t.Helper()
				movingBorderReply(t, d.command("attribute @s minecraft:block_interaction_range base set "+base), "commands.attribute.base_value.set.success")
			}
			check("creative default", 6, center, true)
			setRange("4")
			check("creative exact", 6, center, false)
			setRange("4.0001")
			check("creative inside", 6, center, true)
			movingBorderReply(t, d.command("gamemode survival"), "commands.gamemode.success.self")
			setRange("4.5")
			check("survival exact", 6, center, false)
			setRange("4.5001")
			check("survival inside", 6, center, true)
			setRange("0")
			check("reduced reach", 3, center, false)
		})
	}
}

// A block inside the player's extended reach can open a menu or place
// on the far face, even when the resulting block is beyond that reach.
func TestExtendedBlockUseWireParity(t *testing.T) {
	const name = "LongBlockUse"
	targets := requireBlackboxFiles(t, map[string]string{"view-distance": "2", "simulation-distance": "2"},
		map[string]string{"ops.json": opsJSONFor(name)}, nil)
	defer targets.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
			defer cancel()
			c := compactSaveOpen(t, ctx, host.addr, 776, name)
			d := movingBorderDriver{t: t, ctx: ctx, client: c}
			placeNoteUsePlayer(t, ctx, c, [3]float64{0.5, -60, 0.5})
			noteUseCondition(t, &d, "if entity @s[gamemode=creative]")
			movingBorderReply(t, d.command("setblock 8 -59 0 dirt"), "commands.setblock.success")
			movingBorderReply(t, d.command("setblock 8 -59 1 chest"), "commands.setblock.success")
			if err := c.Command("item replace entity @s weapon.mainhand with stone 3"); err != nil {
				t.Fatal(err)
			}
			waitNoteUsePacket(t, ctx, c, "held stone", func(p conformance.Packet) bool {
				st, _, ok := openBookHeldSlot(t, p, 0)
				return ok && st.ID == server.ItemStone && st.Count == 3
			})
			waitNoteUseTicks(&d)
			noteUseCondition(t, &d, "if block 8 -59 0 dirt")
			noteUseCondition(t, &d, "if block 8 -59 1 chest")
			noteUseCondition(t, &d, "if block 9 -59 0 air")
			for i, extended := range []bool{false, true} {
				if extended {
					movingBorderReply(t, d.command("attribute @s minecraft:block_interaction_range base set 7"), "commands.attribute.base_value.set.success")
				}
				seq := int32(900 + 2*i)
				var placed []world.Block
				observe := func(p conformance.Packet) {
					placed = appendNoteUseUpdate(t, placed, p, [3]int32{9, -59, 0})
				}
				sendHeldNoteHeadUse(t, ctx, c, [3]int32{8, -59, 0}, 5, [3]float32{1, 0.5, 0.5}, seq, observe)
				want := "air"
				if extended {
					want = "stone"
				}
				marker := fmt.Sprintf("placed-%d", seq)
				if err := c.Command(fmt.Sprintf("execute if block 9 -59 0 %s run tellraw @s %q", want, marker)); err != nil {
					t.Fatal(err)
				}
				var matched bool
				noteUseFence(t, ctx, c, marker+"-done", func(p conformance.Packet) {
					observe(p)
					matched = matched || compactSaveLiteralToken(p, marker)
				})
				var expected []world.Block
				if extended {
					expected = []world.Block{world.Stone, world.Stone}
				}
				if !matched || !slices.Equal(placed, expected) {
					t.Errorf("extended=%t want %s, matched=%t updates=%v", extended, want, matched, placed)
				}
				wire := activeMenuBookWire{t: t, states: map[int32]int32{}}
				sendHeldNoteHeadUse(t, ctx, c, [3]int32{8, -59, 1}, 1, [3]float32{0.5, 1, 0.5}, seq+1, wire.read)
				noteUseFence(t, ctx, c, fmt.Sprintf("open-%d", seq), wire.read)
				t.Logf("extended=%t placement=%v chest=%d slots=%d", extended, placed, wire.window, wire.fullSlots)
				if !extended {
					if wire.window != 0 || wire.fullWindow != 0 {
						t.Fatalf("unexpected chest %v", wire.events)
					}
				} else if wire.window != 1 || wire.menu != 2 || wire.fullWindow != 1 || wire.fullSlots != 63 || wire.fullBook.ID != server.ItemStone || wire.fullBook.Count != 3 {
					t.Errorf("missing chest and hotbar contents: %v", wire.events)
				}
			}
		})
	}
}
