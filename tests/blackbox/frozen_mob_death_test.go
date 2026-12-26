//go:build blackbox

package blackbox

import (
	"fmt"
	"slices"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// The corpse does not age while frozen. Its pose and health are
// visible to a tracking client before the first world step.
func TestFrozenMobDeathMetadataParity(t *testing.T) {
	withRelationPair(t, func(t *testing.T, d *combatClock, _ *conformance.PlayClient) {
		const clock = "bodyClock"
		d.command("scoreboard objectives add "+clock+" minecraft.custom:minecraft.play_time", "commands.scoreboard.objectives.add.success")
		d.waitForPlayerClock(clock)
		d.waitForEntityTicks([2]int32{0, 0})
		d.command("gamerule minecraft:mob_drops false", "commands.gamerule.set")
		for i, kind := range []string{"cow", "pig", "zombie", "creeper", "bat", "sheep"} {
			var id int32
			var events []string
			d.observe = func(f conformance.Packet) {
				r := protocol.NewPacketReader(f.Data)
				switch f.ID {
				case server.IDPlaySpawnEntity:
					n, a := r.VarInt()
					_, b := r.UUID()
					typ, c := r.VarInt()
					if a != nil || b != nil || c != nil {
						t.Fatalf("bad spawn %x", f.Data)
					}
					if typ == mustEType(t, kind) {
						if id != 0 || n <= 0 {
							t.Fatalf("unexpected %s id %d", kind, n)
						}
						id = n
					}
				case server.IDPlayEntityEvent:
					n, err := r.Int()
					if err != nil {
						t.Fatal(err)
					}
					if id != 0 && n == id {
						b, _ := r.Read(r.Remaining())
						events = append(events, fmt.Sprintf("event %x", b))
					}
				case server.IDPlayEntityMetadata:
					n, err := r.VarInt()
					if err != nil {
						t.Fatal(err)
					}
					if id != 0 && n == id {
						b, _ := r.Read(r.Remaining())
						events = append(events, fmt.Sprintf("data %x", b))
					}
				}
			}
			tag := fmt.Sprintf("Body%d", i)
			sel := "@e[tag=" + tag + ",limit=1]"
			relReplies(t, d, fmt.Sprintf("summon %s %d -60 12 {Tags:[%s],NoAI:1b}", kind, 4+i, tag), "commands.summon.success")
			d.waitPlayerFrames(clock, 3)
			if id == 0 || len(events) == 0 {
				t.Fatalf("missing %s pairing id %d, events %q", kind, id, events)
			}
			events = nil
			if i%2 == 0 {
				relReplies(t, d, "kill "+sel, "commands.kill.success.single")
			} else {
				relReplies(t, d, "damage "+sel+" 100 minecraft:generic", "commands.damage.success")
			}
			d.waitPlayerFrames(clock, 4)
			want := []string{"event 03", "data 061407090300000000ff"}
			if !slices.Equal(events, want) {
				t.Errorf("%s death while frozen %q want %q", kind, events, want)
			}
			events = nil
			d.advance(2)
			d.waitPlayerFrames(clock, 2)
			if len(events) != 0 {
				t.Errorf("%s late death frames %q", kind, events)
			}
		}
	})
}
