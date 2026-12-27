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

// The projectile's owner in add_entity and the cause of each hurt
// event are independent. A detached UUID still has saved identity
// but no corresponding runtime ID. A minecart can be an owner but
// cannot take living-shooter credit for a blast.
func TestProjectileOwnerImpactParity(t *testing.T) {
	withContactClockBB(t, func(t *testing.T, c *combatClock) {
		c.extra = append(c.extra, server.IDPlayDamageEvent)
		const shot = "@e[tag=OwnedShot,limit=1]"
		summon := func(kind, cmd string) int32 {
			t.Helper()
			var id int32
			c.observe = func(q conformance.Packet) {
				if q.ID != server.IDPlaySpawnEntity {
					return
				}
				sp, ok := dfDecodeSpawn(q.Data)
				if !ok || sp.typ != mustEType(t, kind) || id != 0 {
					t.Fatal(kind, "spawn", sp)
				}
				id = sp.eid
			}
			c.command("summon "+kind+" "+cmd, "commands.summon.success")
			c.now()
			if id <= 0 {
				t.Fatal(kind, "missing")
			}
			c.observe = nil
			return id
		}
		mob := summon("villager", "4.5 136 14.5 {Tags:[Owner],NoAI:1b,Silent:1b,NoGravity:1b,UUID:[I;31,-2,3,8]}")
		cart := summon("minecart", "5.5 136 14.5 {Tags:[Owner],Silent:1b,NoGravity:1b,UUID:[I;71,-2,3,8]}")
		for _, kind := range contactTypesBB {
			for _, l := range []struct {
				tail  string
				owner int32
			}{
				{",Owner:[I;31,-2,3,8]", mob},
				{",Owner:[I;71,-2,3,8]", cart},
				{",Owner:[I;1,2,3,4]", 0},
			} {
				label := kind + l.tail
				victim := summon("villager", "8.5 136 8.5 {Tags:[Victim],NoGravity:1b,NoAI:1b,Silent:1b}")
				// This body encloses the origin, so only a blast can damage it.
				origin := summon("villager", "6.5 136 8.5 {Tags:[Victim],NoGravity:1b,NoAI:1b,Silent:1b}")
				var id int32
				var got []bodyDamageBB
				blasts, removes := 0, 0
				c.observe = func(q conformance.Packet) {
					r := protocol.NewPacketReader(q.Data)
					switch q.ID {
					case server.IDPlaySpawnEntity:
						sp, ok := dfDecodeSpawn(q.Data)
						if !ok {
							t.Fatal("spawn")
						}
						if sp.typ == mustEType(t, kind) {
							if id != 0 || sp.data != l.owner {
								t.Fatal(label, sp, l.owner)
							}
							id = sp.eid
						}
					case server.IDPlayDamageEvent:
						v, a := r.VarInt()
						k, b := r.VarInt()
						cause, x := r.VarInt()
						direct, y := r.VarInt()
						source, z := r.Bool()
						if a != nil || b != nil || x != nil || y != nil || z != nil || source || r.Remaining() != 0 || blasts != 0 || removes != 0 {
							t.Fatalf("%s damage %x after blast %d removal %d", label, q.Data, blasts, removes)
						}
						got = append(got, bodyDamageBB{v, k, cause, direct})
					case 0x24:
						e := decodeExplode(t, q.Data)
						if e.radius != 1 || e.x != 8.199999988079071 || e.y != 136.5 || e.z != 8.5 || removes != 0 {
							t.Fatal(label, e)
						}
						blasts++
					case server.IDPlayRemoveEntity:
						n, _ := r.VarInt()
						for range n {
							if v, _ := r.VarInt(); id > 0 && id == v {
								removes++
							}
						}
					}
				}
				c.command(fmt.Sprintf("summon %s 6.5 136.5 8.5 {Tags:[OwnedShot],Motion:[7d,0d,0d],acceleration_power:0d,NoGravity:1b%s}", kind, l.tail), "commands.summon.success")
				c.advance(1)
				c.now()
				if id <= 0 {
					t.Fatal(label, "no shot")
				}
				if kind == "llama_spit" {
					relData(t, c, "data get entity "+shot+" Pos", "[13.5d,136.5d,8.5d]")
					relData(t, c, "data get entity "+shot+" Motion", "[6.930000066757202d,0.0d,0.0d]")
				} else {
					c.command("execute unless entity "+shot, "commands.execute.conditional.pass")
				}
				c.observe = nil
				var want []bodyDamageBB
				wantBlasts, wantRemoves := 0, 1
				var cause, living int32
				if l.owner > 0 {
					cause = l.owner + 1
				}
				if l.owner == mob {
					living = cause
				}
				switch kind {
				case "egg", "snowball", "ender_pearl":
					want = append(want, bodyDamageBB{victim, 45, cause, id + 1})
				case "fireball", "small_fireball":
					if cause == 0 {
						want = append(want, bodyDamageBB{victim, 47, id + 1, id + 1})
					} else {
						want = append(want, bodyDamageBB{victim, 14, cause, id + 1})
					}
				case "wither_skull":
					if living == 0 {
						want = append(want, bodyDamageBB{victim, 27, 0, 0})
					} else {
						want = append(want, bodyDamageBB{victim, 50, living, id + 1})
					}
				case "shulker_bullet":
					want = append(want, bodyDamageBB{victim, 30, living, id + 1})
				case "llama_spit":
					wantRemoves = 0
					if living != 0 {
						want = append(want, bodyDamageBB{victim, 38, living, id + 1})
					}
				}
				if kind == "fireball" || kind == "wither_skull" {
					wantBlasts = 1
					k := int32(9)
					if living != 0 {
						k = 35
					}
					want = append(want, bodyDamageBB{origin, k, living, id + 1})
				}
				if !slices.Equal(got, want) || blasts != wantBlasts || removes != wantRemoves {
					t.Fatalf("%s damage %v want %v blasts %d want %d removals %d want %d", label, got, want, blasts, wantBlasts, removes, wantRemoves)
				}
				// A pearl can move its owner into the path of the next shot.
				c.capture("tp @e[tag=Owner,type=villager] 4.5 136 14.5")
				c.capture("tp @e[tag=Owner,type=minecart] 5.5 136 14.5")
				c.capture("tp @e[tag=Victim] 14.5 126 14.5")
				c.capture("kill @e[type=!player,tag=!Owner,distance=..36]")
			}
		}
	})
}
