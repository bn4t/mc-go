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

// Observe both initial packets and every edit. Metadata compares the
// effective color even when a different input changes the raw tag.
func TestCollarValueParity(t *testing.T) {
	withRelationPair(t, func(t *testing.T, d *combatClock, _ *conformance.PlayClient) {
		const clock = "petclock"
		d.command("scoreboard objectives add "+clock+" minecraft.custom:minecraft.play_time", "commands.scoreboard.objectives.add.success")
		d.waitForPlayerClock(clock)
		for _, tc := range []struct{ kind, base, index string }{
			{"cat", "0903412000000f0001", "17"},
			{"wolf", "0903410000000f0001", "15"},
		} {
			var id, first int32
			var got []string
			d.observe = func(f conformance.Packet) {
				r := protocol.NewPacketReader(f.Data)
				switch f.ID {
				case server.IDPlaySpawnEntity:
					n, a := r.VarInt()
					_, b := r.UUID()
					typ, c := r.VarInt()
					kind, _ := server.EntityTypeName(typ)
					if a != nil || b != nil || c != nil || kind != tc.kind || n <= 0 || id != 0 {
						t.Fatalf("unexpected add %x", f.Data)
					}
					id = n
				case server.IDPlayEntityMetadata:
					n, a := r.VarInt()
					if a != nil {
						t.Fatal(a)
					}
					if n == id && id > 0 {
						meta, _ := r.Read(r.Remaining())
						got = append(got, fmt.Sprintf("%x", meta))
					}
				}
			}
			color := func(n int) string { return tc.index + fmt.Sprintf("01%02x", n) }
			check := func(sel string, n int, want ...string) {
				t.Helper()
				d.waitPlayerFrames(clock, 3)
				relData(t, d, "data get entity "+sel+" CollarColor", fmt.Sprintf("%db", n))
				if id == 0 || !slices.Equal(got, want) {
					t.Fatalf("%s ID %d metadata %v want %v", sel, id, got, want)
				}
				got = nil
			}
			type input struct {
				value string
				n     int
			}
			for i, v := range []input{
				{"", 14}, {"0b", 0}, {"15b", 15}, {"1b", 1}, {"14b", 14}, {"16b", 0}, {"-1b", 0}, {"33", 0}, {"-128", 0}, {"255", 0}, {"2.8d", 2}, {"'blue'", 14}, {"'12'", 14}, {"true", 1}, {"[5b]", 14},
			} {
				id = 0
				tag := fmt.Sprintf("%s%d", tc.kind, i)
				extra := ""
				if v.value != "" {
					extra = ",CollarColor:" + v.value
				}
				relReplies(t, d, fmt.Sprintf("summon %s 7 -59 8 {Tags:[%s],NoAI:1b%s}", tc.kind, tag, extra), "commands.summon.success")
				body := tc.base
				if v.n != 14 {
					body += color(v.n)
				}
				check("@e[tag="+tag+",limit=1]", v.n, body+"ff", body+"ff")
				if i == 0 {
					first = id
				}
			}
			id = first
			sel := "@e[tag=" + tc.kind + "0,limit=1]"
			previous := 14
			for i, v := range []input{
				{"3b", 3}, {"3b", 3}, {"-1b", 0}, {"16b", 0}, {"2.8d", 2}, {"'blue'", 14}, {"7b", 7}, {"", 14}, {"0b", 0}, {"23", 0}, {"'12'", 14}, {"true", 1}, {"14b", 14},
			} {
				cmd := "data modify entity " + sel + " CollarColor set value " + v.value
				if v.value == "" {
					cmd = "data remove entity " + sel + " CollarColor"
				}
				result := "commands.data.entity.modified"
				if i == 1 {
					result = "commands.data.merge.failed"
				}
				relReplies(t, d, cmd, result)
				if v.n == previous {
					check(sel, v.n)
				} else {
					check(sel, v.n, color(v.n)+"ff")
				}
				previous = v.n
			}
		}
	})
}
