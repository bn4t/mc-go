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

// With all entries at their defaults the add has no pairing metadata.
// Keep the spawn bundle's closing delimiter and the first dirty update.
func TestInitialHealthPacketParity(t *testing.T) {
	withRelationPair(t, func(t *testing.T, d *combatClock, _ *conformance.PlayClient) {
		const clock = "hpclock"
		d.command("scoreboard objectives add "+clock+" minecraft.custom:minecraft.play_time", "commands.scoreboard.objectives.add.success")
		d.waitForPlayerClock(clock)
		delimiter := server.LatestVersion().IDs.PlayBundleDelimiter
		d.extra = []int32{delimiter}
		for i, kind := range []string{"creeper", "creeper", "creeper", "cow", "armor_stand", "pig", "slime", "magma_cube", "blaze", "bee", "horse", "wolf", "cat", "chicken", "zombie", "skeleton"} {
			var id int32
			var seen []string
			inside := false
			d.observe = func(f conformance.Packet) {
				r := protocol.NewPacketReader(f.Data)
				switch f.ID {
				case delimiter:
					if len(f.Data) != 0 {
						t.Fatalf("delimiter has body %x", f.Data)
					}
					inside = !inside
					if id > 0 && !inside && !slices.Contains(seen, "close") {
						seen = append(seen, "close")
					}
				case server.IDPlaySpawnEntity:
					n, a := r.VarInt()
					_, b := r.UUID()
					typ, c := r.VarInt()
					name, ok := server.EntityTypeName(typ)
					if !inside || id != 0 || n <= 0 || a != nil || b != nil || c != nil || !ok || name != kind {
						t.Fatalf("%s unexpected entity %x", kind, f.Data)
					}
					id = n
				case server.IDPlayEntityMetadata:
					n, err := r.VarInt()
					if err != nil {
						t.Fatal(err)
					}
					if n != id || id == 0 {
						return
					}
					payload, err := r.Read(r.Remaining())
					if err != nil {
						t.Fatal(err)
					}
					seen = append(seen, fmt.Sprintf("%x", payload))
				}
			}
			tag := fmt.Sprintf("Hp%d", i)
			fields, health := "Health:1f", "1.0f"
			want := []string{"close", "09033f800000ff"}
			switch i {
			case 0:
				fields, health = "Health:2f", "2.0f"
				want = []string{"090340000000ff", "close", "090340000000ff"}
			case 1:
				fields += ",NoGravity:1b"
				want = []string{"050801ff", "close", "05080109033f800000ff"}
			}
			relReplies(t, d, "summon "+kind+" 7 -59 8 {Tags:["+tag+"],"+fields+"}", "commands.summon.success")
			d.waitPlayerFrames(clock, 3)
			relData(t, d, "data get entity @e[tag="+tag+",limit=1] Health", health)
			if id == 0 || !slices.Equal(seen, want) {
				t.Fatalf("%s %s id %d metadata %v want %v", kind, fields, id, seen, want)
			}
		}
	})
}
