//go:build blackbox

package blackbox

import (
	"bytes"
	"context"
	"fmt"
	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"strings"
	"testing"
	"time"
)

// One frozen step includes both the detonation and the golem tick.
// Observe the source IDs and the hurt age on each side of that boundary.
func TestEntityExplosionParity(t *testing.T) {
	withEffectiveSpawnServers(t, func(t *testing.T, addr, dir string, save func() error) {
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
		defer cancel()
		p := compactSaveOpen(t, ctx, addr, 776, effectiveDriverName)
		defer p.Close()
		d := newRespawnBlockDriver(t, ctx, p)
		d.enter("minecraft:overworld")
		d.require("gamerule mob_drops false", "commands.gamerule.set")
		observeField := func(sel, field string) string {
			for _, q := range d.command("data get entity " + sel + " " + field) {
				if q.ID == server.IDPlaySystemChatCB {
					_, args, ok := componentArgs(fmt.Sprintf("%#x:%s", q.ID, q.Data))
					if ok && len(args) == 2 {
						return strings.ReplaceAll(playerRotationTextBB(args[1]), " ", "")
					}
				}
			}
			return "none"
		}
		d.require("gamerule tnt_explodes true", "commands.gamerule.set")
		i := 0
		for _, first := range []bool{false, true} {
			for _, want := range []struct{ label, health, motion, velocity string }{
				{"tnt", "78.00328f", "[0.4364923049825307d,0.2437536797590272d,0.0d]", "71df7fff3e62"},
				{"tnt-wall", "99.0f", "[0.0d,0.0d,0.0d]", "00"},
				{"tnt-low", "97.96441f", "[0.031178023178232664d,0.017410977903976128d,0.0d]", "f10f7fff0472"},
				{"creeper", "89.666664f", "[0.28912481123437755d,0.16588536596034226d,0.0d]", "01947fff2a76"},
				{"creeper-wall", "99.0f", "[0.0d,0.0d,0.0d]", "00"},
				{"creeper-low", "98.4881f", "[0.020651773154233125d,0.01184895524114257d,0.0d]", "890a7fff0306"},
				{"charged", "52.333332f", "[0.5782496224687551d,0.3317707319206845d,0.0d]", "01287fff54eb"},
				{"charged-wall", "99.0f", "[0.0d,0.0d,0.0d]", "00"},
				{"charged-low", "96.90476f", "[0.04130354630846625d,0.02369791048228514d,0.0d]", "21157fff060e"},
			} {
				spec := want.label
				i++
				d.reset()
				if strings.HasSuffix(spec, "-wall") {
					d.require("fill 12 132 7 12 136 13 bedrock", "commands.fill.success")
				}
				if strings.HasSuffix(spec, "-low") {
					d.require("setblock 12 132 10 bedrock", "commands.setblock.success")
				}
				tag := fmt.Sprintf("blastMob%d", i)
				sel := "@e[tag=" + tag + ",limit=1]"
				summon := func(kind, pos, data string) int32 {
					t.Helper()
					if e := p.Command("summon " + kind + " " + pos + " " + data); e != nil {
						t.Fatal(e)
					}
					typ, ok := server.EntityTypeID(kind)
					if !ok {
						t.Fatal(kind)
					}
					var result int32
					waitNoteUsePacket(t, ctx, p, kind, func(q conformance.Packet) bool {
						if q.ID != server.IDPlaySpawnEntity {
							return false
						}
						r := protocol.NewPacketReader(q.Data)
						id, _ := r.VarInt()
						_, _ = r.UUID()
						entity, _ := r.VarInt()
						x, _ := r.Double()
						y, _ := r.Double()
						z, _ := r.Double()
						if typ != entity || pos != fmt.Sprintf("%g %g %g", x, y, z) {
							return false
						}
						result = id
						return true
					})
					return result
				}
				kind, data := "creeper", "{Tags:[\"bSrc\"],NoAI:1b,Silent:1b,NoGravity:1b,Fuse:1s,ignited:1b}"
				if strings.HasPrefix(spec, "tnt") {
					kind = "tnt"
					data = "{Tags:[\"bSrc\"],fuse:1,NoGravity:1b,Motion:[0.0d,0.0d,0.0d],explosion_power:4.0f}"
				} else if strings.HasPrefix(spec, "charged") {
					data = strings.TrimSuffix(data, "}") + ",powered:1b}"
				}
				var src int32
				if first {
					src = summon(kind, "10.5 132 10.5", data)
				}
				victim := summon("iron_golem", "14.5 132 10.5", fmt.Sprintf("{Tags:[\"%s\"],NoAI:1b,NoGravity:1b,Silent:1b}", tag))
				if !d.matches("if data entity " + sel + " {Health:100f,Pos:[14.5d,132d,10.5d]}") {
					t.Fatal("bad golem")
				}
				if !first {
					src = summon(kind, "10.5 132 10.5", data)
				}
				if !d.matches("if data entity @e[tag=bSrc,limit=1] {Pos:[10.5d,132.0d,10.5d]}") {
					t.Fatal("missing source", spec)
				}
				if src <= 0 || victim <= 0 || (src < victim) != first {
					t.Fatalf("trial %d invalid source %d, victim %d", i, src, victim)
				}
				y, radius := 132.0, float32(3)
				damage := damageBodyBB(victim, 35, src, src, nil)
				if kind == "tnt" {
					y, radius = 132.0612500011921, 4
					damage = damageBodyBB(victim, 9, -1, src, nil)
				} else if strings.HasPrefix(spec, "charged") {
					radius = 6
				}
				var row []string
				motions := 0
				read := func(c, key string) []any {
					packets := capturePlayCommand(t, p, c, server.IDPlayDamageEvent, server.IDPlayEntityMotion, server.IDPlayEntityEvent, 0x24, server.IDPlaySystemChatCB)
					for _, q := range packets {
						r := protocol.NewPacketReader(q.Data)
						switch q.ID {
						case server.IDPlayDamageEvent, server.IDPlayEntityMotion:
							id, e := r.VarInt()
							if e != nil {
								t.Fatal(e)
							}
							if id != victim {
								continue
							}
							if q.ID == server.IDPlayDamageEvent {
								if !bytes.Equal(q.Data, damage) {
									t.Errorf("trial %d damage %x want %x", i, q.Data, damage)
								}
								row = append(row, "damage")
							} else {
								motions++
								rest, _ := r.Read(r.Remaining())
								row = append(row, fmt.Sprintf("%x", rest))
							}
						case server.IDPlayEntityEvent:
							id, _ := r.Int()
							ev, _ := r.Byte()
							if id == victim {
								row = append(row, fmt.Sprintf("event%d", ev))
							}
						case 0x24:
							b := decodeExplode(t, q.Data)
							if b.x != 10.5 || b.y != y || b.z != 10.5 || b.radius != radius {
								t.Fatalf("trial %d blast %+v", i, b)
							}
							row = append(row, "blast")
						}
					}
					return movingBorderReply(t, packets, key)
				}
				read("tick step 1", "commands.tick.step.success")
				for j := 0; j < 90; j++ {
					age := read("time query gametime", "commands.time.query.gametime")
					if fmt.Sprint(age[0]) == fmt.Sprint(d.frozenAge+1) {
						break
					}
					time.Sleep(10 * time.Millisecond)
				}
				d.frozenAge++
				read("time query gametime", "commands.time.query.gametime")
				// A nonzero push is sent again on the next tracker update, even
				// when gameplay is frozen. Bound the wait and retain all replies.
				need := 2
				if want.velocity == "00" {
					need = 1
				}
				for j := 0; j < 30 && motions < need; j++ {
					time.Sleep(10 * time.Millisecond)
					read("time query gametime", "commands.time.query.gametime")
				}
				d.expectAge(d.frozenAge)
				after, motion, hurt := observeField(sel, "Health"), observeField(sel, "Motion"), observeField(sel, "HurtTime")
				age := "10s"
				if first {
					age = "9s"
				}
				packets := "damage blast" + strings.Repeat(" "+want.velocity, need)
				if !d.matches("unless entity @e[tag=bSrc]") {
					t.Fatalf("trial %d source still present", i)
				}
				if after != want.health || motion != want.motion || hurt != age || strings.Join(row, " ") != packets {
					t.Errorf("trial %d %s source first %t got %s %s %s %v want %s %s %s %s", i, spec, first, after, motion, hurt, row, want.health, want.motion, age, packets)
				}
				d.require("tp "+sel+" 0.5 132 0.5", "commands.teleport.success.location.single")
			}
		}
	})
}
