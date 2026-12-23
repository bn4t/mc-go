//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// Ordinary boats accept the base Silent and NoGravity flags. The spawn
// fixture deliberately also supplies NoAI, a tag from the Mob family.
func TestBoatBaseFlagsWireParity(t *testing.T) {
	const editor, watcher = "BoatEditor", "BoatFlags"
	hosts := requireBlackboxFiles(t, map[string]string{"view-distance": "2", "simulation-distance": "2"}, map[string]string{"ops.json": opsJSONFor(editor, watcher)}, nil)
	defer hosts.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", hosts.vanilla}, {"mc-go", hosts.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
			defer cancel()
			a := joinBoatViewer(t, ctx, host.addr, editor, .5)
			w := joinBoatViewer(t, ctx, host.addr, watcher, 4.5)
			movingBorderReply(t, a.command("tick freeze"), "commands.tick.status.frozen")
			age := a.age()
			a.command("scoreboard objectives add boating minecraft.custom:minecraft.play_time")
			a.command("scoreboard objectives setdisplay sidebar boating")
			boat := w.spawnAt("oak_boat", 1.5, -60, `["FlagBoat"]`)
			check := func(label string, silent, noGravity bool, want ...string) {
				t.Helper()
				var updates []string
				var frame int32
				read := func(p conformance.Packet) {
					r := protocol.NewPacketReader(p.Data)
					switch p.ID {
					case server.IDPlayEntityMetadata:
						id, err := r.VarInt()
						if err != nil {
							t.Fatal(err)
						}
						if id == boat {
							updates = append(updates, fmt.Sprintf("%x", p.Data[len(p.Data)-r.Remaining():]))
						}
					case server.IDPlayUpdateScore:
						who, x := r.String()
						obj, y := r.String()
						n, z := r.VarInt()
						if x != nil || y != nil || z != nil {
							t.Fatal("invalid score")
						}
						if who == watcher && obj == "boating" {
							frame = n
						}
					}
				}
				tag := w.query(boat, read)
				for key, enabled := range map[string]bool{"Silent": silent, "NoGravity": noGravity} {
					value, present := tag[key]
					if present != enabled || present && value != int8(1) {
						t.Errorf("%s %s=%#v want enabled=%t", label, key, value, enabled)
					}
				}
				if _, found := tag["NoAI"]; found {
					t.Errorf("%s saved NoAI on boat", label)
				}
				initial := frame
				waitNoteUsePacket(t, ctx, w.client, label, func(p conformance.Packet) bool {
					read(p)
					if initial == 0 {
						initial = frame
					}
					return frame >= initial+5
				})
				t.Logf("%s updates %v", label, updates)
				if !slices.Equal(updates, want) {
					t.Errorf("%s got %v want %v", label, updates, want)
				}
			}
			check("spawn", true, true, "040801050801ff", "040801050801ff")
			a.step(age, 1)
			check("first world tick", true, true)
			edit := func(patch, expected string, silent, noGravity bool) {
				t.Helper()
				movingBorderReply(t, a.command("data merge entity @e[tag=FlagBoat,limit=1] "+patch), "commands.data.entity.modified")
				check(patch, silent, noGravity, expected)
			}
			edit("{Silent:0b,NoGravity:0b}", "040800050800ff", false, false)
			edit("{Silent:1b}", "040801ff", true, false)
			edit("{NoGravity:1b}", "050801ff", true, true)
			edit("{Silent:0b}", "040800ff", false, true)
			a.step(age+1, 2)
			check("settled", false, true)
		})
	}
}

func joinBoatViewer(t *testing.T, ctx context.Context, addr, name string, x float64) *entityReachProbe {
	t.Helper()
	c := compactSaveOpen(t, ctx, addr, 776, name)
	placeNoteUsePlayer(t, ctx, c, [3]float64{x, -60, .5})
	return &entityReachProbe{movingBorderDriver: &movingBorderDriver{t: t, ctx: ctx, client: c}}
}
