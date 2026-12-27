//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// Each charge hits the same bedrock top. Capture the complete
// post-contact tracker response before sending another setup command.
func (d *respawnBlockDriver) windBurstStep(kind string, victim int32) (explodePkt, string) {
	t, p := d.t, d.client
	t.Helper()
	src := d.summonTracked(kind, "8.5 132.125 10.5", "{Tags:[\"WindSource\"],Motion:[0d,-0.25d,0d],acceleration_power:0d}")
	if d.entityField("@e[tag=WindSource,limit=1]", "Motion") != "[0.0d,-0.25d,0.0d]" {
		t.Fatal("shot setup", kind)
	}
	var seq []string
	var blasts []explodePkt
	read := func(command, key string) []any {
		t.Helper()
		ps := capturePlayCommand(t, p, command, 0x24, server.IDPlayEntityMotion, server.IDPlayRemoveEntity, server.IDPlayDamageEvent)
		for _, q := range ps {
			r := protocol.NewPacketReader(q.Data)
			switch q.ID {
			case 0x24:
				blasts = append(blasts, decodeExplode(t, q.Data))
				seq = append(seq, "blast")
			case server.IDPlayEntityMotion, server.IDPlayDamageEvent:
				n, err := r.VarInt()
				if err != nil {
					t.Fatal(err)
				}
				if n == victim {
					if q.ID == server.IDPlayDamageEvent {
						t.Fatalf("%s damaged %d", kind, victim)
					}
					rest, err := r.Read(r.Remaining())
					if err != nil {
						t.Fatal(err)
					}
					seq = append(seq, fmt.Sprintf("%x", rest))
				}
			case server.IDPlayRemoveEntity:
				n, err := r.VarInt()
				if err != nil {
					t.Fatal(err)
				}
				for j := int32(0); j < n; j++ {
					v, err := r.VarInt()
					if err != nil {
						t.Fatal(err)
					}
					if v == src {
						seq = append(seq, "remove")
					}
				}
			}
		}
		return movingBorderReply(t, ps, key)
	}
	read("tick step 1", "commands.tick.step.success")
	d.frozenAge++
	for j := 0; j < 80; j++ {
		args := read("time query gametime", "commands.time.query.gametime")
		if len(args) == 1 && fmt.Sprint(args[0]) == fmt.Sprint(d.frozenAge) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(160 * time.Millisecond)
	read("time query gametime", "commands.time.query.gametime")
	d.expectAge(d.frozenAge)
	if len(blasts) != 1 || !d.matches("unless entity @e[tag=WindSource]") {
		t.Fatalf("%s expiry: %v", kind, seq)
	}
	b := blasts[0]
	radius, particle, sound := float32(1.2), int32(34), int32(1773)
	if kind == "breeze_wind_charge" {
		radius, particle, sound = 3, 33, 211
	}
	if b.x != 8.5 || b.y != 132.25 || b.z != 10.5 || b.radius != radius || b.particleID != particle || b.soundHolder != sound || fmt.Sprintf("%x", b.blockParticles) != "00" {
		t.Fatalf("%s explosion %+v", kind, b)
	}
	return b, strings.Join(seq, " ")
}

func (d *respawnBlockDriver) windCover(cover string) {
	d.t.Helper()
	d.command("fill 9 132 9 9 135 11 air")
	if !d.matches("if block 9 132 10 air if block 9 133 10 air") {
		d.t.Fatal("uncleared barrier")
	}
	top, block := 132, "bedrock"
	switch cover {
	case "wall":
		top = 135
	case "low":
	case "slab":
		block = "stone_slab"
	case "pane":
		block = "glass_pane"
	default:
		return
	}
	d.require(fmt.Sprintf("fill 9 132 9 9 %d 11 %s", top, block), "commands.fill.success")
	if !d.matches(fmt.Sprintf("if block 9 %d 10 %s", top, block)) {
		d.t.Fatal(cover)
	}
}

func withWindCoverServers(t *testing.T, run func(*testing.T, *respawnBlockDriver)) {
	t.Helper()
	withEffectiveSpawnServers(t, func(t *testing.T, addr, dir string, save func() error) {
		ctx, cancel := context.WithTimeout(t.Context(), 6*time.Minute)
		defer cancel()
		p := compactSaveOpen(t, ctx, addr, 776, effectiveDriverName)
		defer p.Close()
		d := newRespawnBlockDriver(t, ctx, p)
		d.enter("minecraft:overworld")
		d.require("gamerule mob_drops false", "commands.gamerule.set")
		d.require("time set 18000", "commands.time.set.absolute")
		run(t, d)
	})
}

func TestWindBurstCoverParity(t *testing.T) {
	withWindCoverServers(t, func(t *testing.T, d *respawnBlockDriver) {
		d.require("tp @s 4.5 132 4.5", "commands.teleport.success.location.single")
		// The live double vector and the compressed tracker payload are
		// distinct observations. The two edge positions straddle the
		// smaller burst's reach by less than a millionth of a block.
		type push struct {
			x, y float64
			wire string
		}
		cases := []struct {
			mob, variant string
			x            float64
			wind, breeze push
		}{
			{"pig", "open", 10.125, push{0.36628508557280187, 0.11608419312630326, "81bb7fff1db6"}, push{0.6920565697735926, 0.21932869140520098, "49627fff3823"}},
			{"pig", "open", 10.5, push{0.18924798716869287, 0.04873135534233133, "d9607fff0c76"}, push{0.6430941821727602, 0.1655967473097177, "39497fff2a63"}},
			{"pig", "wall", 10.5, push{0, 0, ""}, push{0, 0, ""}},
			{"pig", "low", 10.5, push{0, 0, ""}, push{0, 0, ""}},
			{"pig", "slab", 10.5, push{0, 0, ""}, push{0, 0, ""}},
			{"pig", "far", 11.5, push{0, 0, ""}, push{0.4910834534044226, 0.08430265715942416, "61fb7fff1592"}},
			{"pig", "edge", 10.8869437, push{2.389195048396779e-08, 5.154857300348693e-09, ""}, push{0.5865040594751999, 0.12654239906861653, "412c7fff2063"}},
			{"pig", "edge", 10.8869438, push{0, 0, ""}, push{0.5865040443649954, 0.12654239050704297, "412c7fff2063"}},
			{"cow", "open", 10.5, push{0.17302574940785856, 0.09083851431387042, "91587fff173e"}, push{0.5879684876705698, 0.308683442008788, "012d7fff4f03"}},
			{"iron_golem", "open", 10.5, push{0.1366381055493199, 0.13971246813650967, "f1457fff23c2"}, push{0.464317597542256, 0.47476476119926747, "b1ed7fff7986"}},
			{"iron_golem", "low", 10.75, push{0, 0, ""}, push{0, 0, ""}},
			{"zombie", "open", 10.5, push{0.15671247043551917, 0.11675079122172508, "31507fff1de2"}, push{0.5325334209296951, 0.39673740113194006, "99107fff658f"}},
			{"zombie", "low", 10.5, push{0, 0, ""}, push{0, 0, ""}},
			{"zombie", "wall", 10.5, push{0, 0, ""}, push{0, 0, ""}},
			{"pig", "resist", 10.5, push{0.04731199679217322, 0.012182838835582832, "31187fff031e"}, push{0.16077354554319004, 0.04139918682742943, "49527fff0a96"}},
			{"pig", "immune", 10.5, push{0, 0, ""}, push{0, 0, ""}},
			{"pig", "scale", 10.5, push{0.1782923318453017, 0.08000868731623549, "415b7fff147a"}, push{0.605865156354469, 0.27188200047002875, "29367fff4597"}},
			{"pig", "small", 10.5, push{0.19499400457392596, 0.012918352105669693, "d1637fff034e"}, push{0.662620045666753, 0.04389857565570844, "39537fff0b3b"}},
			{"zombie", "slab", 10.5, push{0.04178999429565638, 0.03113354594953422, "61157fff07f6"}, push{0.14200891965426063, 0.10579664581957546, "b1487fff1b12"}},
			{"iron_golem", "slab", 10.75, push{0.025608762814990558, 0.023275520849088554, "190d7fff05f2"}, push{0.2304006500585559, 0.20940859864352063, "f1757fff359a"}},
			{"pig", "open", 10.875, push{0.00590106924954027, 0.0012796002438306385, "01037fff0052"}, push{0.5883073482275922, 0.12756980038796037, "292d7fff20a7"}},
			{"pig", "open", 14.375, push{0, 0, ""}, push{0.019871009166243188, 0.001741884159380115, "290a7fff0072"}},
			{"pig", "open", 14.5, push{0, 0, ""}, push{0, 0, ""}},
		}
		for _, kind := range []string{"wind_charge", "breeze_wind_charge"} {
			for i, c := range cases {
				d.windCover(c.variant)
				extra := ""
				switch c.variant {
				case "resist":
					extra = ",attributes:[{id:\"minecraft:explosion_knockback_resistance\",base:0.75d}]"
				case "immune":
					extra = ",attributes:[{id:\"minecraft:explosion_knockback_resistance\",base:1d}]"
				case "scale":
					extra = ",attributes:[{id:\"minecraft:scale\",base:1.5d}]"
				case "small":
					extra = ",attributes:[{id:\"minecraft:scale\",base:0.5d}]"
				}
				tag := fmt.Sprintf("WindCover%d", i)
				sel := "@e[tag=" + tag + ",limit=1]"
				id := d.summonTracked(c.mob, fmt.Sprintf("%g 132 10.5", c.x), "{Tags:[\""+tag+"\"],NoAI:1b,Silent:1b,NoGravity:1b,PersistenceRequired:1b"+extra+"}")
				before := windEntityDataVector(t, d.movingBorderDriver, sel, "Motion")
				health := d.entityField(sel, "Health")
				if before != [3]float64{} || health == "none" {
					t.Fatal("setup", c, health, before)
				}

				b, seq := d.windBurstStep(kind, id)
				if b.hasKB {
					t.Fatalf("distant observer received impulse: %v", b.kb)
				}
				got := windEntityDataVector(t, d.movingBorderDriver, sel, "Motion")
				after := d.entityField(sel, "Health")
				at := windEntityDataVector(t, d.movingBorderDriver, sel, "Pos")
				if at != [3]float64{c.x, 132, 10.5} || health != after {
					t.Errorf("victim %v %v %v %v", c, at, health, after)
				}
				want := c.wind
				if kind == "breeze_wind_charge" {
					want = c.breeze
				}
				packets := "blast remove"
				if want.wire != "" {
					packets += " " + want.wire
				}
				if got != [3]float64{want.x, want.y, 0} || seq != packets {
					t.Errorf("%s %d got %v %q want %+v", kind, i, got, seq, want)
				}
				// Dead mobs linger and can still push the next test subject.
				d.require("tp "+sel+" 3.5 132 15.5", "commands.teleport.success.location.single")
				if at := windEntityDataVector(t, d.movingBorderDriver, sel, "Pos"); at != [3]float64{3.5, 132, 15.5} {
					t.Fatal("cleanup", at)
				}
				d.require("kill "+sel, "commands.kill.success.single")
			}
		}
	})
}

func TestWindPlayerCoverParity(t *testing.T) {
	withWindCoverServers(t, func(t *testing.T, d *respawnBlockDriver) {
		d.require("gamerule natural_health_regeneration false", "commands.gamerule.set")
		d.require("gamemode survival", "commands.gamemode.success.self")
		d.require("attribute @s gravity base set 0", "commands.attribute.base_value.set.success")
		d.command("effect give @s instant_health 1 6 true")
		d.step(d.frozenAge, 5)
		d.frozenAge += 5

		// A present zero vector means the player was inside the radius
		// with complete shielding or resistance. An absent field places
		// an otherwise eligible player outside.
		type push struct {
			x, y    float64
			present bool
		}
		cases := []struct {
			variant      string
			x            float64
			wind, breeze push
		}{
			{"open", 10.125, push{0.29376871763360274, 0.247669627420821, true}, push{0.5550446333744864, 0.46794532330443417, true}},
			{"open", 10.5, push{0.16122340548612696, 0.11043803314238351, true}, push{0.5478622819157788, 0.3752856644185139, true}},
			{"wall", 10.5, push{0, 0, true}, push{0, 0, true}},
			{"low", 10.5, push{0, 0, true}, push{0, 0, true}},
			{"slab", 10.5, push{0.042992910371888744, 0.029450143707246874, true}, push{0.14609661613040625, 0.10007618239764976, true}},
			{"pane", 10.5, push{0, 0, true}, push{0, 0, true}},
			{"far", 11.5, push{0, 0, false}, push{0.4532425955579803, 0.20698078602522071, true}},
			{"edge", 10.9, push{0, 0, false}, push{0.5191998362010415, 0.2963765741963186, true}},
			{"inside", 10.875, push{0.005230394853017882, 0.00301711198887367, true}, push{0.5214444359218325, 0.30079110724183217, true}},
			{"resist", 10.5, push{0.04030585137153174, 0.027609508285595878, true}, push{0.1369655704789447, 0.09382141610462848, true}},
			{"immune", 10.5, push{0, 0, true}, push{0, 0, true}},
			{"scale", 10.5, push{0.1321109012857034, 0.1440008868110938, true}, push{0.4489334512324498, 0.48933747682814094, true}},
			{"small", 10.5, push{0.1881838311829079, 0.052691472955546825, true}, push{0.6394780141298598, 0.17905384471867797, true}},
			{"far", 14.5, push{0, 0, false}, push{0, 0, false}},
			{"inside", 14.375, push{0, 0, false}, push{0.01942602416817778, 0.004529983523920691, true}},
		}
		for _, kind := range []string{"wind_charge", "breeze_wind_charge"} {
			for i, c := range cases {
				d.windCover(c.variant)
				k, scale := "0", "1"
				switch c.variant {
				case "resist":
					k = "0.75"
				case "immune":
					k = "1"
				case "scale":
					scale = "1.5"
				case "small":
					scale = "0.5"
				}
				d.require("attribute @s explosion_knockback_resistance base set "+k, "commands.attribute.base_value.set.success")
				d.require("attribute @s scale base set "+scale, "commands.attribute.base_value.set.success")
				d.require(fmt.Sprintf("tp @s %g 132 10.5 0 0", c.x), "commands.teleport.success.location.single")
				d.step(d.frozenAge, 2)
				d.frozenAge += 2
				if at := windEntityDataVector(t, d.movingBorderDriver, "@s", "Pos"); at != [3]float64{c.x, 132, 10.5} {
					t.Fatal("player position", at, c)
				}
				health := d.entityField("@s", "Health")
				if health != "20.0f" {
					t.Fatal("initial health", health)
				}

				b, seq := d.windBurstStep(kind, d.client.EntityID)
				if after := d.entityField("@s", "Health"); health != after {
					t.Errorf("player %v health %v %v", c, health, after)
				}
				want := c.wind
				if kind == "breeze_wind_charge" {
					want = c.breeze
				}
				if b.hasKB != want.present || b.kb != [3]float64{want.x, want.y, 0} || seq != "blast remove" {
					t.Errorf("%s %d got %t %v %q want %+v", kind, i, b.hasKB, b.kb, seq, want)
				}
			}
		}
	})
}
