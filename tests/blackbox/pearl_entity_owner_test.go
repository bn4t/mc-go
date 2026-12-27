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

// A pearl uses its position at the start of the impact step. Query
// the owner on that step before it can move away. A moving owner
// keeps the velocity it had after its own tick.
func TestEnderPearlEntityOwnerParity(t *testing.T) {
	withContactClockBB(t, func(t *testing.T, c *combatClock) {
		c.extra = append(c.extra, server.IDPlayDamageEvent)
		c.command("setblock 9 136 8 stone", "commands.setblock.success")
		for i, tc := range []struct{ kind, health, motion string }{
			{"villager", "20.0f", "[0.125d,-0.0625d,0.25d]"},
			{"armor_stand", "20.0f", "[0.125d,-0.0625d,0.25d]"},
			{"minecart", "", "[0.11281249716877939d,-0.056406248584389695d,0.22562499433755878d]"},
			{"pig", "10.0f", "[0.125d,-0.0625d,0.25d]"},
			{"item", "5s", "[0.1200500046730042d,-0.0600250023365021d,0.2401000093460084d]"},
			{"snowball", "", "[0.12251250236034394d,-0.06125625118017197d,0.2450250047206879d]"},
			{"oak_boat", "", "[0.10124999463558204d,-0.0625d,0.20249998927116408d]"},
			{"arrow", "", "[0.12251250236034394d,-0.06125625118017197d,0.2450250047206879d]"},
		} {
			for step := 1; step <= 2; step++ {
				tag := ""
				if tc.kind == "item" {
					tag = ",Item:{id:apple,count:1}"
				}
				speed, x, at, v := "7", "6.5", "34", "[0.0d,0.0d,0.0d]"
				if step == 2 {
					tag += ",Motion:[0.125d,-0.0625d,0.25d]"
					speed, x, at, v = "2", "8.480000019073486", "43", tc.motion
				}
				var id, shotID int32
				var events []string
				c.observe = func(q conformance.Packet) {
					r := protocol.NewPacketReader(q.Data)
					switch q.ID {
					case server.IDPlaySpawnEntity:
						sp, ok := dfDecodeSpawn(q.Data)
						if !ok {
							t.Fatal("spawn")
						}
						if sp.typ == mustEType(t, tc.kind) {
							if id > 0 {
								t.Fatal("repeat owner")
							}
							id = sp.eid
						}
						if sp.typ == mustEType(t, "ender_pearl") {
							if shotID != 0 || id <= 0 || sp.data != id {
								t.Fatal(tc.kind, "owner", id, sp)
							}
							shotID = sp.eid
						}
					case server.IDPlayRemoveEntity:
						n, err := r.VarInt()
						if err != nil || n < 0 || int(n) > r.Remaining() {
							t.Fatal("remove count", q.Data)
						}
						for range n {
							z, err := r.VarInt()
							if err != nil {
								t.Fatal("remove id", q.Data)
							}
							if z == shotID && z > 0 {
								events = append(events, "remove")
							}
						}
						if r.Remaining() != 0 {
							t.Fatal("remove tail", q.Data)
						}
					case server.LatestVersion().IDs.PlaySound:
						sound, err := r.VarInt()
						if err != nil {
							t.Fatal("sound", q.Data)
						}
						if sound == 1323 {
							if len(q.Data) < 8 {
								t.Fatal("short sound")
							}
							events = append(events, fmt.Sprintf("%x", q.Data[:len(q.Data)-8]))
						}
					case server.IDPlayDamageEvent:
						if z, err := r.VarInt(); err != nil || z == id {
							t.Fatalf("%s owner damaged %x", tc.kind, q.Data)
						}
					}
				}
				uid := fmt.Sprintf("[I;31,-2,3,%d]", i*2+step)
				c.command(fmt.Sprintf("summon %s 4.5 136 14.5 {Tags:[PearlOwner],UUID:%s,Rotation:[37f,15f],NoAI:1b,NoGravity:1b,Silent:1b,fall_distance:4.5d%s}", tc.kind, uid, tag), "commands.summon.success")
				c.now()
				const get = "data get entity @e[tag=PearlOwner,limit=1] "
				c.command("summon ender_pearl 6.5 136.5 8.5 {Tags:[Pearl],NoGravity:1b,Motion:["+speed+"d,0d,0d],Owner:"+uid+"}", "commands.summon.success")
				if step == 2 {
					c.advance(1)
					c.now()
					relData(t, c, "data get entity @e[tag=Pearl,limit=1] Pos", "[8.480000019073486d,136.5d,8.5d]")
					if len(events) > 0 {
						t.Fatal(tc.kind, "early", events)
					}
					if tc.kind == "villager" {
						relData(t, c, get+"fall_distance", "4.5d")
					}
				}
				c.advance(1)
				c.now()
				relData(t, c, get+"UUID", uid)
				relData(t, c, get+"Pos", "["+x+"d,136.5d,8.5d]")
				relData(t, c, get+"Motion", v)
				relData(t, c, get+"fall_distance", "0.0d")
				if tc.health != "" {
					relData(t, c, get+"Health", tc.health)
				}
				if tc.kind == "villager" || tc.kind == "pig" || tc.kind == "armor_stand" {
					relData(t, c, get+"Rotation", "[37.0f,15.0f]")
				}
				// Compare the full teleport sound except for its random 64-bit seed.
				want := []string{"ab0a07000000" + at + "00000444000000443f8000003f800000", "remove"}
				if id <= 0 || shotID <= 0 || !slices.Equal(events, want) {
					t.Fatal(tc.kind, step, id, shotID, events, want)
				}
				c.observe = nil
				c.capture("tp @e[tag=PearlOwner] 14.5 126 14.5")
				c.capture("kill @e[type=!player,distance=..40]")
				c.advance(21)
			}
		}
	})
}
