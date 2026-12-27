//go:build blackbox

package blackbox

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestRespawnBlockMobParity(t *testing.T) {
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
		// The final columns are the live typed field values, then the
		// ordered packet sequence. Each bare hex value is one encoded
		// velocity following the tracked entity ID.
		center := [3]float64{10.5, 132.5, 10.5}
		for i, c := range []struct {
			kind                           string
			x                              float64
			cover, health, motion, packets string
		}{
			{"iron_golem", 13.5, "open", "57.697002f", "[0.5971352484096945d,0.35728593881773524d,0.0d]", "damage blast b1317fff5b73 b1317fff5b73 ack"},
			{"iron_golem", 13.5, "wall", "99.0f", "[0.0d,0.0d,0.0d]", "damage blast 00 ack"},
			{"iron_golem", 13.5, "low", "85.4492f", "[0.2559151090035858d,0.15312254672873662d,0.0d]", "damage blast 01837fff2732 01837fff2732 ack"},
			{"iron_golem", 13.5, "half", "99.0f", "[0.0d,0.0d,0.0d]", "damage blast 00 ack"},
			{"iron_golem", 13.5, "water", "57.697002f", "[0.5971352484096945d,0.35728593881773524d,0.0d]", "damage blast b1317fff5b73 b1317fff5b73 ack"},
			{"iron_golem", 18.5, "open", "90.67641f", "[0.19362492856142816d,0.04344459519252166d,0.0d]", "damage blast 19637fff0b1e 19637fff0b1e ack"},
			{"iron_golem", 21.5, "open", "100.0f", "[0.0d,0.0d,0.0d]", "blast ack"},
			{"ravager", 15.5, "open", "72.92435f", "[0.4798206423073719d,0.1314708678896281d,0.0d]", "damage blast a1f57fff21a6 a1f57fff21a6 ack"},
			{"cow", 19.5, "open", "5.208221f", "[0.098224895712508d,0.008731101320697598d,0.0d]", "damage blast 41327fff023a 41327fff023a ack"},
			{"cow", 13.5, "open", "none", "none", "damage event3 blast 31587fff2de3 31587fff2de3 ack"},
			{"iron_golem", 15.5, "move", "72.92435f", "[0.5682463815808784d,-0.03189954186759192d,0.3d]", "damage blast e922a664f7d3 e922a664f7d3 ack"},
			{"iron_golem", 15.5, "resist", "72.92435f", "[0.1170615953952196d,0.04202511453310202d,0.0d]", "damage blast e93b7fff0abe e93b7fff0abe ack"},
			{"iron_golem", 15.5, "immune", "72.92435f", "[0.0d,0.0d,0.0d]", "damage blast 00 ack"},
			{"iron_golem", 15.5, "farwall", "99.0f", "[0.0d,0.0d,0.0d]", "damage blast 00 ack"},
			{"iron_golem", 15.5, "slab", "88.12791f", "[0.2341231907904392d,0.08405022906620405d,0.0d]", "damage blast d9777fff1582 d9777fff1582 ack"},
			{"iron_golem", 15.5, "fence", "85.23464f", "[0.28429244994691316d,0.10206099386890034d,0.0d]", "damage blast 89917fff1a1e 89917fff1a1e ack"},
			{"iron_golem", 15.5, "pane", "78.56819f", "[0.38881172357559945d,0.1395834146964363d,0.0d]", "damage blast 09c77fff23ba 09c77fff23ba ack"},
			{"iron_golem", 15.5, "pool", "72.92435f", "[0.4682463815808784d,0.1681004581324081d,0.0d]", "damage blast b1ef7fff2b06 b1ef7fff2b06 ack"},
			{"iron_golem", 15.5, "invincible", "100.0f", "[0.4682463815808784d,0.1681004581324081d,0.0d]", "blast b1ef7fff2b06 ack"},
			{"iron_golem", 15.5, "scaled", "72.92435f", "[0.4682463815808784d,0.1681004581324081d,0.0d]", "damage blast b1ef7fff2b06 b1ef7fff2b06 ack"},
			{"iron_golem", 15.5, "side", "99.0f", "[0.0d,0.0d,0.0d]", "damage blast 00 ack"},
			{"iron_golem", 15.5, "bottom", "82.14248f", "[0.3344617091033872d,0.12007175867159667d,0.0d]", "damage blast 31ab7fff1eba 31ab7fff1eba ack"},
			{"iron_golem", 15.5, "trapdoor", "84.22602f", "[0.30101552702918477d,0.10806457879660976d,0.0d]", "damage blast 199a7fff1ba6 199a7fff1ba6 ack"},
			{"iron_golem", 15.5, "stairs", "92.50803f", "[0.15050776351459239d,0.05403228939830488d,0.0d]", "damage blast 094d7fff0dd2 094d7fff0dd2 ack"},
			{"iron_golem", 20.48, "edge", "98.97379f", "[7.364626643915028E-4d,1.3245997382468834E-4d,0.0d]", "damage blast 59007fff0006 59007fff0006 ack"},
			{"iron_golem", 20.49, "out", "100.0f", "[0.0d,0.0d,0.0d]", "blast ack"},
			{"ravager", 15.5, "bottom", "83.54133f", "[0.31988043773809427d,0.08764724787184353d,0.0d]", "damage blast c1a37fff166e c1a37fff166e ack"},
			{"cow", 19.5, "baby", "5.208221f", "[0.09859021378732388d,0.0020813489316149052d,0.0d]", "damage blast 71327fff0086 71327fff0086 ack"},
		} {
			d.reset()
			d.require("setblock 10 132 10 respawn_anchor[charges=1]", "commands.setblock.success")
			extra := ""
			switch c.cover {
			case "move":
				extra = ",Motion:[0.1d,-0.2d,0.3d]"
			case "resist":
				extra = ",attributes:[{id:\"minecraft:explosion_knockback_resistance\",base:0.75d}]"
			case "immune":
				extra = ",attributes:[{id:\"minecraft:explosion_knockback_resistance\",base:1.0d}]"
			case "scaled":
				extra = ",attributes:[{id:\"minecraft:scale\",base:0.5d}]"
			case "invincible":
				extra = ",Invulnerable:1b"
			case "baby":
				extra = ",Age:-2000"
			case "farwall":
				d.require("fill 13 132 7 13 136 13 bedrock", "commands.fill.success")
			case "side":
				d.require("fill 13 132 7 13 136 10 bedrock", "commands.fill.success")
			case "slab":
				d.require("setblock 12 132 10 stone_slab[type=top]", "commands.setblock.success")
			case "bottom":
				d.require("setblock 12 132 10 stone_slab", "commands.setblock.success")
			case "fence":
				d.require("setblock 12 132 10 oak_fence", "commands.setblock.success")
			case "pane":
				d.require("setblock 12 132 10 glass_pane", "commands.setblock.success")
			case "pool":
				d.require("fill 12 132 9 12 134 11 water", "commands.fill.success")
			case "trapdoor":
				d.require("setblock 12 132 10 oak_trapdoor[half=top]", "commands.setblock.success")
			case "stairs":
				d.require("setblock 12 132 10 stone_stairs[facing=east]", "commands.setblock.success")
			case "wall":
				d.require("fill 12 132 7 12 136 13 bedrock", "commands.fill.success")
			case "low":
				d.require("setblock 12 132 10 bedrock", "commands.setblock.success")
			case "half":
				d.require("fill 12 132 7 12 136 10 bedrock", "commands.fill.success")
			case "water":
				d.require("setblock 9 132 10 water", "commands.setblock.success")
			}
			tag := fmt.Sprintf("badpoint%d", i)
			sel := "@e[tag=" + tag + ",limit=1]"
			if err := p.Command(fmt.Sprintf("summon %s %g 132 10.5 {Tags:[\"%s\"],NoGravity:1b,NoAI:1b,Silent:1b%s}", c.kind, c.x, tag, extra)); err != nil {
				t.Fatal(err)
			}
			typ, ok := server.EntityTypeID(c.kind)
			if !ok {
				t.Fatal(c.kind)
			}
			var victim int32
			waitNoteUsePacket(t, ctx, p, c.kind, func(q conformance.Packet) bool {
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
				if typ != entity || x != c.x || y != 132 || z != 10.5 {
					return false
				}
				victim = id
				return true
			})
			initial := "100.0f"
			if c.kind == "cow" {
				initial = "10.0f"
			}
			if !d.matches(fmt.Sprintf("if data entity %s {Pos:[%gd,132.0d,10.5d],Health:%s%s}", sel, c.x, initial, extra)) || !d.matches("if block 10 132 10 respawn_anchor[charges=1]") {
				t.Fatalf("trial %d %s %s setup", i, c.kind, c.cover)
			}
			var row []string
			d.click(0, 10, int32(i+650), func(q conformance.Packet) {
				r := protocol.NewPacketReader(q.Data)
				switch q.ID {
				case server.IDPlayDamageEvent, server.IDPlayEntityMotion, server.IDPlayHurtAnimation:
					id, e := r.VarInt()
					if e != nil {
						t.Fatal(e)
					}
					if id != victim {
						return
					}
					switch q.ID {
					case server.IDPlayDamageEvent:
						if !bytes.Equal(q.Data, damageBodyBB(victim, 1, -1, -1, &center)) {
							t.Errorf("trial %d damage %x", i, q.Data)
						}
						row = append(row, "damage")
					case server.IDPlayEntityMotion:
						rest, _ := r.Read(r.Remaining())
						row = append(row, fmt.Sprintf("%x", rest))
					default:
						t.Errorf("trial %d unexpected hurt animation %x", i, q.Data)
					}
				case server.IDPlayEntityEvent:
					id, e := r.Int()
					ev, u := r.Byte()
					if e != nil || u != nil || r.Remaining() != 0 {
						t.Fatalf("bad entity event %x", q.Data)
					}
					if id == victim {
						row = append(row, fmt.Sprintf("event%d", ev))
					}
				case 0x24:
					b := decodeExplode(t, q.Data)
					if [3]float64{b.x, b.y, b.z} != center || b.radius != 5 {
						t.Fatalf("trial %d origin %+v", i, b)
					}
					row = append(row, "blast")
				case server.IDPlayBlockChangedAck:
					row = append(row, "ack")
				}
			})
			after, motion, hurt := observeField(sel, "Health"), observeField(sel, "Motion"), observeField(sel, "HurtTime")
			expectedHurt := "10s"
			if c.health == "none" {
				expectedHurt = "none"
			} else if c.health == initial {
				expectedHurt = "0s"
			}
			if after != c.health || motion != c.motion || hurt != expectedHurt || strings.Join(row, " ") != c.packets {
				t.Errorf("trial %d %s %s at %g got %s %s %s %v want %s %s %s %s", i, c.kind, c.cover, c.x, after, motion, hurt, row, c.health, c.motion, expectedHurt, c.packets)
			}
			if !d.matches("unless block 10 132 10 respawn_anchor") {
				t.Fatalf("trial %d anchor remains", i)
			}
			if c.health == "none" {
				if !d.matches("unless entity " + sel) {
					t.Fatal("lethal victim remained selectable")
				}
			} else {
				d.require("tp "+sel+" 0.5 132 0.5", "commands.teleport.success.location.single")
			}
			d.expectAge(d.frozenAge)
		}
	})
}
