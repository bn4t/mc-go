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

func TestProjectileOwnerDataParity(t *testing.T) {
	withWindCoverServers(t, func(t *testing.T, d *respawnBlockDriver) {
		d.require("tp @s 4.5 132 4.5", "commands.teleport.success.location.single")
		c := &combatClock{t: t, peer: d.client, age: d.frozenAge}
		c.advance(10)
		const owner = "[I;31,-2,3,8]"
		const shot = "@e[tag=OwnerProbe,limit=1]"
		const get = "data get entity " + shot + " "
		var shooter int32
		c.observe = func(q conformance.Packet) {
			if q.ID == server.IDPlaySpawnEntity {
				sp, ok := dfDecodeSpawn(q.Data)
				if !ok || sp.typ != mustEType(t, "villager") || shooter != 0 {
					t.Fatal("bad shooter", sp)
				}
				shooter = sp.eid
			}
		}
		c.command("summon villager 11.5 146 13.5 {UUID:"+owner+",NoGravity:1b,NoAI:1b,Silent:1b}", "commands.summon.success")
		c.now()
		if shooter <= 0 {
			t.Fatal("missing shooter")
		}
		for _, kind := range slices.Concat(contactTypesBB, []string{"arrow", "spectral_arrow", "trident"}) {
			for i, tc := range []struct {
				tail, uuid           string
				id                   int32
				left, fired, charged bool
			}{
				{"", "", 0, false, false, false},
				{",Owner:" + owner + ",HasBeenShot:1b,LeftOwner:1b,dangerous:1b", owner, shooter, true, true, true},
				{",Owner:[1,2,3,4],HasBeenShot:0b,LeftOwner:0b,dangerous:2b", "[I;1,2,3,4]", 0, false, false, true},
			} {
				label := fmt.Sprintf("%s flight %d", kind, i)
				var id int32
				var skull []string
				c.observe = func(q conformance.Packet) {
					switch q.ID {
					case server.IDPlaySpawnEntity:
						sp, ok := dfDecodeSpawn(q.Data)
						if !ok || sp.typ != mustEType(t, kind) || id != 0 || sp.data != tc.id {
							t.Fatal(label, "spawn", sp, "shooter", tc.id)
						}
						id = sp.eid
					case server.IDPlayEntityMetadata:
						if kind == "wither_skull" {
							r := protocol.NewPacketReader(q.Data)
							if n, _ := r.VarInt(); n == id && n > 0 {
								b, _ := r.Read(r.Remaining())
								skull = append(skull, fmt.Sprintf("%x", b))
							}
						}
					}
				}
				check := func(uid string, left, fired, charged bool) {
					t.Helper()
					if uid == "" {
						c.command("execute unless data entity "+shot+" Owner", "commands.execute.conditional.pass")
					} else {
						relData(t, c, get+"Owner", uid)
					}
					if left {
						relData(t, c, get+"LeftOwner", "1b")
					} else {
						c.command("execute unless data entity "+shot+" LeftOwner", "commands.execute.conditional.pass")
					}
					flag := func(b bool) string {
						if b {
							return "1b"
						}
						return "0b"
					}
					relData(t, c, get+"HasBeenShot", flag(fired))
					if kind == "wither_skull" {
						relData(t, c, get+"dangerous", flag(charged))
					}
				}
				c.command("summon "+kind+" 8.5 146.5 8.5 {Tags:[OwnerProbe],Motion:[0.125d,0d,0d],acceleration_power:0d"+tc.tail+"}", "commands.summon.success")
				check(tc.uuid, tc.left, tc.fired, tc.charged)
				if id <= 0 {
					t.Fatal(label, "no shot")
				}
				c.advance(1)
				check(tc.uuid, true, true, tc.charged)
				if kind == "wither_skull" {
					v := "0.11874999850988388d"
					if tc.charged {
						v = "0.09125000238418579d"
					}
					relData(t, c, get+"Motion", "["+v+",0.0d,0.0d]")
				}
				c.command("data merge entity "+shot+" {Owner:"+owner+",LeftOwner:0b,HasBeenShot:0b,dangerous:0b}", "commands.data.entity.modified")
				check(owner, false, false, false)
				c.advance(1)
				check(owner, true, true, false)
				c.command("data remove entity "+shot+" Owner", "commands.data.entity.modified")
				check("", true, true, false)
				var want []string
				if kind == "wither_skull" && tc.charged {
					want = []string{"080801ff", "080801ff", "080800ff"}
				}
				if !slices.Equal(skull, want) {
					t.Fatal(label, "charged metadata", skull, "want", want)
				}
				c.observe = nil
				c.command("kill "+shot, "commands.kill.success.single")
			}
		}
	})
}
