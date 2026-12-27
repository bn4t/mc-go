//go:build blackbox

package blackbox

import (
	"bytes"
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestPlayerBlastCoverParity(t *testing.T) {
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
		d.command("difficulty normal")
		d.require("attribute @s max_health base set 200", "commands.attribute.base_value.set.success")
		d.require("attribute @s gravity base set 0", "commands.attribute.base_value.set.success")
		d.command("effect give @s instant_health 1 6 true")
		d.step(d.frozenAge, 24)
		d.frozenAge += 24
		d.require("gamerule natural_health_regeneration false", "commands.gamerule.set")
		// Knockback in the explosion packet is the impulse only. On
		// survival hits the hurt update includes the previous travel speed.
		cases := []struct{ cover, health, kb, resting, falling string }{
			{"air", "200.0f", "[0 0.16093862834552203 -0.5747808130726068]", "", ""},
			{"wall", "200.0f", "[0 0 -0]", "", ""},
			{"bedrock", "200.0f", "[0 0 -0]", "", ""},
			{"stone_slab", "200.0f", "[0 0.09656318084438913 -0.3448685015474065]", "", ""},
			{"stone_slab[type=top]", "200.0f", "[0 0.06437545229747779 -0.22991232865500333]", "", ""},
			{"glass_pane", "200.0f", "[0 0.11444524959470383 -0.40873303252662885]", "", ""},
			{"oak_fence", "200.0f", "[0 0.07152827979760366 -0.25545814104669223]", "", ""},
			{"water", "200.0f", "[0 0.16093862834552203 -0.5747808130726068]", "", ""},
			{"oak_trapdoor[half=top]", "200.0f", "[0 0.09656318084438913 -0.3448685015474065]", "", ""},
			{"stone_stairs[facing=south]", "200.0f", "[0 0 -0]", "", ""},
			{"resistant", "200.0f", "[0 0.04023465708638051 -0.1436952032681517]", "", ""},
			{"immune", "200.0f", "[0 0 -0]", "", ""},
			{"side", "200.0f", "[0 0 -0]", "", ""},
			{"hurt-wall", "199.0f", "[0 0 -0]", "00", "f9ff7ffeebed"},
			{"hurt-bottom", "181.97632f", "[0 0.09656318084438913 -0.3448685015474065]", "f9ff53db18b5", "f9ff53db04a5"},
			{"hurt-pane", "177.83853f", "[0 0.11444524959470383 -0.40873303252662885]", "f9ff4baf1d49", "f9ff4baf0939"},
			{"hurt-full", "165.63936f", "[0 0.16093862834552203 -0.5747808130726068]", "f9ff366d2931", "f9ff366d151d"},
			{"hurt-resistant", "165.63936f", "[0 0.04023465708638051 -0.1436952032681517]", "f9ff6d9b0a49", "f9ff6d9af639"},
			{"hurt-immune", "165.63936f", "[0 0 -0]", "00", "f9ff7ffeebed"},
		}
		center := [3]float64{10.5, 132.5, 10.5}
		seq := int32(700)
		for _, gravity := range []bool{false, true} {
			if gravity {
				d.require("attribute @s gravity base set 0.08", "commands.attribute.base_value.set.success")
			}
			for _, tc := range cases {
				c := tc.cover
				if gravity && tc.resting == "" {
					continue
				}
				seq++
				d.reset()
				d.require("tp @s 10.5 132 6.5 0 0", "commands.teleport.success.location.single")
				if !gravity && c == "hurt-wall" {
					d.require("gamemode survival", "commands.gamemode.success.self")
				}
				d.require("setblock 10 132 10 respawn_anchor[charges=1]", "commands.setblock.success")
				k := "0"
				switch c {
				case "air", "hurt-full":
				case "wall", "hurt-wall":
					d.require("fill 8 132 8 12 135 8 bedrock", "commands.fill.success")
				case "side":
					d.require("fill 8 132 8 10 135 8 bedrock", "commands.fill.success")
				case "hurt-bottom":
					d.require("setblock 10 132 8 stone_slab", "commands.setblock.success")
				case "hurt-pane":
					d.require("setblock 10 132 8 glass_pane", "commands.setblock.success")
				case "resistant", "hurt-resistant":
					k = "0.75"
				case "immune", "hurt-immune":
					k = "1"
				default:
					d.require("setblock 10 132 8 "+c, "commands.setblock.success")
				}
				d.require("attribute @s explosion_knockback_resistance base set "+k, "commands.attribute.base_value.set.success")
				if strings.HasPrefix(c, "hurt") {
					d.command("effect give @s instant_health 1 6 true")
					d.step(d.frozenAge, 24)
					d.frozenAge += 24
					d.require("tp @s 10.5 132 6.5 0 0", "commands.teleport.success.location.single")
				}
				if gravity {
					d.step(d.frozenAge, 5)
					d.frozenAge += 5
				}
				if !d.matches("if block 10 132 10 respawn_anchor[charges=1] if data entity @s {Pos:[10.5d,132.0d,6.5d]}") {
					t.Fatal("bad input", c)
				}
				velocity := observeField("@s", "Motion")
				before := observeField("@s", "Health")
				startMotion := "[0.0d,0.0d,0.0d]"
				motion := tc.resting
				if gravity {
					startMotion = "[0.0d,-0.0784000015258789d,0.0d]"
					motion = tc.falling
				}
				if velocity != startMotion || before != "200.0f" {
					t.Fatalf("gravity=%t %s health=%s motion=%s want 200 and %s", gravity, c, before, velocity, startMotion)
				}
				var row []string
				d.click(0, 10, seq, func(q conformance.Packet) {
					switch q.ID {
					case server.IDPlayDamageEvent, server.IDPlayEntityMotion, server.IDPlayHurtAnimation:
						r := protocol.NewPacketReader(q.Data)
						id, e := r.VarInt()
						if e != nil {
							t.Fatal(e)
						}
						if id != p.EntityID {
							return
						}
						switch q.ID {
						case server.IDPlayDamageEvent:
							if !bytes.Equal(q.Data, damageBodyBB(id, 1, -1, -1, &center)) {
								t.Errorf("%s damage %x", c, q.Data)
							}
							row = append(row, "damage")
						case server.IDPlayEntityMotion:
							rest, _ := r.Read(r.Remaining())
							row = append(row, fmt.Sprintf("%x", rest))
						default:
							t.Errorf("%s unexpected hurt animation", c)
						}
					case 0x24:
						b := decodeExplode(t, q.Data)
						if [3]float64{b.x, b.y, b.z} != center || b.radius != 5 || !b.hasKB {
							t.Errorf("%s blast %+v", c, b)
						}
						row = append(row, fmt.Sprint(b.kb))
					case server.IDPlayBlockChangedAck:
						row = append(row, "ack")
					}
				})
				want := []string{tc.kb, "ack"}
				if motion != "" {
					want = []string{"damage", tc.kb, motion, "ack"}
				}
				after := observeField("@s", "Health")
				if after != tc.health || !slices.Equal(row, want) {
					t.Errorf("gravity=%t %s got %s %v want %s %v", gravity, c, after, row, tc.health, want)
				}
				if !d.matches("unless block 10 132 10 respawn_anchor") {
					t.Fatalf("%s anchor remains", c)
				}
				d.expectAge(d.frozenAge)
			}
		}
	})
}
