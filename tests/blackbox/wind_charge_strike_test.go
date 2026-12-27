//go:build blackbox

package blackbox

import (
	"bytes"
	"context"
	"encoding/hex"
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// The shot either enters a face or finishes the entire step.
// p is the player, m0 and m1 are the pigs in summon order.
type windReply struct {
	impulse, motion, ball string
}
type windShot struct {
	target, shape, owner string
	x, y, z, v           float64
	center               [3]float64
	victim               string
	wind, breeze         windReply
}

func TestWindChargeStrikeParity(t *testing.T) {
	checkWindShots(t, []windShot{
		{"pig", "cross", "", 6.5, 132.55, 10.5, 6, [3]float64{10.050000011920929, 132.55, 10.5}, "m0",
			windReply{motion: "m0/ba2c7fff2f63 m0/ba2c7fff2f63"},
			windReply{motion: "m0/fa317fff30a3 m0/fa317fff30a3"}},
		{"pig", "end", "", 6.5, 132.55, 10.5, 4, [3]float64{10.050000011920929, 132.55, 10.5}, "m0",
			windReply{motion: "m0/ba2c7fff2f63 m0/ba2c7fff2f63"},
			windReply{motion: "m0/fa317fff30a3 m0/fa317fff30a3"}},
		{"pig", "miss", "", 6.5, 132.55, 10.96, 6, [3]float64{}, "",
			windReply{},
			windReply{}},
		{"pig", "edge", "", 6.5, 132.55, 10.9499, 6, [3]float64{10.050000011920929, 132.55, 10.9499}, "m0",
			windReply{motion: "m0/91dc3c0f40ef m0/91dc3c0f40ef"},
			windReply{motion: "m0/b1f336494673 m0/b1f336494673"}},
		{"pig", "inside", "", 10.5, 132.55, 10.5, 2, [3]float64{}, "",
			windReply{},
			windReply{}},
		{"pig", "behind", "", 6.5, 132.55, 10.5, 6, [3]float64{10.050000011920929, 132.55, 10.5}, "m0",
			windReply{motion: "m0/ba2c7fff2f63 m0/ba2c7fff2f63"},
			windReply{motion: "m0/fa317fff30a3 m0/fa317fff30a3"}},
		{"pig", "before", "", 6.5, 132.55, 10.5, 6, [3]float64{8.75, 132.55, 10.5}, "",
			windReply{},
			windReply{}},
		{"pig", "back", "", 14.5, 132.55, 10.5, -6, [3]float64{10.949999988079071, 132.55, 10.5}, "m0",
			windReply{motion: "m0/3ad37fff2f60 m0/3ad37fff2f60"},
			windReply{motion: "m0/facd7fff30a0 m0/facd7fff30a0"}},
		{"pig", "short", "", 6.5, 132.55, 10.5, 3.5, [3]float64{}, "",
			windReply{},
			windReply{}},
		{"pig", "tangent", "", 6.5, 132.55, 10.5, 3.550000011920929, [3]float64{}, "",
			windReply{},
			windReply{}},
		{"pig", "scale", "", 6.5, 132.55, 11.1, 6, [3]float64{9.825000047683716, 132.55, 11.1}, "m0",
			windReply{motion: "m0/91a64f996063 m0/91a64f996063"},
			windReply{motion: "m0/a9d34593745b m0/a9d34593745b"}},
		{"pig", "second", "", 10.5, 132.55, 10.5, 4, [3]float64{12.050000011920929, 132.55, 10.5}, "m1",
			windReply{motion: "m0/413d7fff0d7d m1/ba2c7fff2f63 m1/ba2c7fff2f63"},
			windReply{motion: "m0/e18f7fff1984 m1/fa317fff30a3 m1/fa317fff30a3"}},
		{"player", "cross", "", 6.5, 132.875, 10.5, 6, [3]float64{10.199999988079071, 132.875, 10.5}, "p",
			windReply{impulse: "[0.28007453436228824 0.695518403813929 0]", motion: "p/0a5f7fff8966"},
			windReply{impulse: "[0.3159495850577934 0.784608110071212 0]", motion: "p/0a647fff9496"}},
		{"player", "end", "", 6.5, 132.875, 10.5, 4, [3]float64{10.199999988079071, 132.875, 10.5}, "p",
			windReply{impulse: "[0.28007453436228824 0.695518403813929 0]", motion: "p/0a5f7fff8966"},
			windReply{impulse: "[0.3159495850577934 0.784608110071212 0]", motion: "p/0a647fff9496"}},
		{"player", "miss", "", 6.5, 132.875, 10.81, 4, [3]float64{}, "",
			windReply{},
			windReply{}},
		{"player", "edge", "", 6.5, 132.875, 10.7999, 6, [3]float64{10.199999988079071, 132.875, 10.7999}, "p",
			windReply{impulse: "[0.2539467017195181 0.6306342882473556 -0.25386204273137297]", motion: "p/625b77218146"},
			windReply{impulse: "[0.2932224771549679 0.728169127327308 -0.2931247246815187]", motion: "p/da6075c18d82"}},
		{"player", "inside", "", 10.5, 132.875, 10.5, 2, [3]float64{}, "",
			windReply{},
			windReply{}},
		{"player", "before", "", 6.5, 132.875, 10.5, 6, [3]float64{8.75, 132.875, 10.5}, "",
			windReply{impulse: "[0 0 0]"},
			windReply{impulse: "[0 0 0]"}},
		{"player", "behind", "", 6.5, 132.875, 10.5, 6, [3]float64{10.199999988079071, 132.875, 10.5}, "p",
			windReply{impulse: "[0.28007453436228824 0.695518403813929 0]", motion: "p/0a5f7fff8966"},
			windReply{impulse: "[0.3159495850577934 0.784608110071212 0]", motion: "p/0a647fff9496"}},
		{"player", "short", "", 6.5, 132.875, 10.5, 3.5, [3]float64{}, "",
			windReply{},
			windReply{}},
		{"player", "back", "", 14.5, 132.875, 10.5, -6, [3]float64{10.800000011920929, 132.875, 10.5}, "p",
			windReply{impulse: "[-0.28007453436228824 0.695518403813929 0]", motion: "p/eaa07fff8965"},
			windReply{impulse: "[-0.3159495850577934 0.784608110071212 0]", motion: "p/ea9b7fff9495"}},
		{"player", "tall", "", 6.5, 133.81, 10.5, 4, [3]float64{}, "",
			windReply{},
			windReply{}},
		{"player", "scale", "", 6.5, 132.875, 10.91, 6, [3]float64{10.049999982118607, 132.875, 10.91}, "p",
			windReply{impulse: "[0.18274348352680292 0.6314802617597227 -0.16649961170832037]", motion: "p/6a517a2d815e"},
			windReply{impulse: "[0.22160051124428037 0.765752880190128 -0.20190267999967496]", motion: "p/da5678f19236"}},
	})
}
func TestWindChargeFirstHitParity(t *testing.T) {
	checkWindShots(t, []windShot{
		{"both", "playerfirst", "", 6.5, 132.55, 10.5, 7, [3]float64{10.199999988079071, 132.55, 10.5}, "p",
			windReply{impulse: "[0.24338040529882127 0.8680567482740711 0]", motion: "m0/11097fff006a p/ea597fff9f0e"},
			windReply{impulse: "[0.24177507189796085 0.862331059346338 0]", motion: "m0/d1347fff0e6f p/aa597fff9e56"}},
		{"both", "pigfirst", "", 6.5, 132.55, 10.5, 7, [3]float64{10.050000011920929, 132.55, 10.5}, "m0",
			windReply{motion: "m0/ba2c7fff2f63 m0/ba2c7fff2f63"},
			windReply{impulse: "[0.5328988210436468 0.2327354056457869 0]", motion: "m0/fa317fff30a3 m0/fa317fff30a3"}},
		{"both", "inside", "", 10.5, 132.55, 10.5, 4, [3]float64{12.050000011920929, 132.55, 10.5}, "m0",
			windReply{impulse: "[-0.3159740312061739 0.2181240079335763 0]", motion: "m0/ba2c7fff2f63 m0/ba2c7fff2f63"},
			windReply{impulse: "[-0.5973716337260883 0.4123791264641647 0]", motion: "m0/fa317fff30a3 m0/fa317fff30a3"}},
		{"player", "survival", "", 6.5, 132.55, 10.5, 6, [3]float64{10.199999988079071, 132.55, 10.5}, "p",
			windReply{impulse: "[0.24338040529882127 0.8680567482740711 0]", motion: "p/ea597fff9f0e"},
			windReply{impulse: "[0.24177507189796085 0.862331059346338 0]", motion: "p/aa597fff9e56"}},
		{"player", "creative", "", 6.5, 132.55, 10.5, 6, [3]float64{10.199999988079071, 132.55, 10.5}, "",
			windReply{impulse: "[0.24338040529882127 0.8680567482740711 0]"},
			windReply{impulse: "[0.24177507189796085 0.862331059346338 0]"}},
		{"player", "spectator", "", 6.5, 132.55, 10.5, 6, [3]float64{}, "",
			windReply{},
			windReply{}},
		{"player", "return", "", 14.5, 132.55, 10.5, -6, [3]float64{10.800000011920929, 132.55, 10.5}, "p",
			windReply{impulse: "[-0.24338040529882127 0.8680567482740711 0]", motion: "p/0aa67fff9f0d"},
			windReply{impulse: "[-0.24177507189796085 0.862331059346338 0]", motion: "p/4aa67fff9e55"}},
		{"fireball", "through", "", 6.5, 132.55, 10.5, 6, [3]float64{10, 132.55, 10.5}, "",
			windReply{ball: "[0.621276079032055d,0.6834037165599983d,0.0d] 0.1d"},
			windReply{ball: "[0.607300734536596d,0.6680308369485976d,0.0d] 0.1d"}},
		{"fireball", "inside", "", 10.5, 132.55, 10.5, 2, [3]float64{}, "",
			windReply{ball: "[0.0d,0.0d,0.0d] 0.0d"},
			windReply{ball: "[0.0d,0.0d,0.0d] 0.0d"}},
		{"fireball", "wall", "", 6.5, 132.55, 10.5, 6, [3]float64{10, 132.55, 10.5}, "",
			windReply{ball: "[0.621276079032055d,0.6834037165599983d,0.0d] 0.1d"},
			windReply{ball: "[0.607300734536596d,0.6680308369485976d,0.0d] 0.1d"}},
		{"pig", "diagonal", "", 6.5, 132.55, 8.5, 6, [3]float64{10.050000011920929, 132.55, 10.275000005960464}, "m0",
			windReply{motion: "m0/a20ca1952a4b m0/a20ca1952a4b"},
			windReply{motion: "m0/f213a27d2c0b m0/f213a27d2c0b"}},
		{"pig", "up", "", 10.5, 131.5, 10.5, 0, [3]float64{10.5, 131.253, 10.5}, "",
			windReply{},
			windReply{}},
		{"pig", "down", "", 10.5, 135.5, 10.5, 0, [3]float64{10.5, 132.89999997615814, 10.5}, "m0",
			windReply{}, windReply{}},
		{"pig", "touch", "", 10.050000011920929, 132.55, 10.5, 2, [3]float64{}, "",
			windReply{},
			windReply{}},
		{"pig", "tall", "", 6.5, 132.9, 10.5, 6, [3]float64{10.050000011920929, 132.9, 10.5}, "m0",
			windReply{motion: "m0/1a147ffee5ef m0/1a147ffee5ef"},
			windReply{motion: "m0/72327ffee163 m0/72327ffee163"}},
		{"pig", "base", "", 6.5, 132.0, 10.5, 6, [3]float64{10.050000011920929, 132, 10.5}, "m0",
			windReply{motion: "m0/11ce7fffdab7 m0/11ce7fffdab7"},
			windReply{motion: "m0/e1bc7fffcc17 m0/e1bc7fffcc17"}},
	})
}

func TestWindChargeOwnerParity(t *testing.T) {
	checkWindShots(t, []windShot{
		{"pig", "nobody", "unresolved", 6.5, 132.55, 10.5, 6, [3]float64{10.050000011920929, 132.55, 10.5}, "m0",
			windReply{motion: "m0/ba2c7fff2f63 m0/ba2c7fff2f63"},
			windReply{motion: "m0/fa317fff30a3 m0/fa317fff30a3"}},
		{"pig", "turn", "p", 6.5, 132.55, 10.9, 6, [3]float64{10.050000011920929, 132.55, 10.9}, "m0",
			windReply{motion: "m0/09ef3f7f4557 m0/09ef3f7f4557"},
			windReply{motion: "m0/12025d65252f m0/12025d65252f"}},
		{"pig", "diagonal", "p", 6.5, 132.55, 8.5, 6, [3]float64{10.050000011920929, 132.55, 10.275000005960464}, "m0",
			windReply{motion: "m0/a20ca1952a4b m0/a20ca1952a4b"},
			windReply{motion: "m0/f213a27d2c0b m0/f213a27d2c0b"}},
		{"pig", "self", "m0", 6.5, 132.55, 10.5, 6, [3]float64{}, "",
			windReply{},
			windReply{}},
		{"pig", "selfleft", "m0", 6.5, 132.55, 10.5, 6, [3]float64{10.050000011920929, 132.55, 10.5}, "m0",
			windReply{motion: "m0/ba2c7fff2f63 m0/ba2c7fff2f63"},
			windReply{motion: "m0/fa317fff30a3 m0/fa317fff30a3"}},
		{"player", "me", "p", 6.5, 132.55, 10.5, 6, [3]float64{}, "",
			windReply{},
			windReply{}},
		{"player", "back", "p", 14.5, 132.55, 10.5, -6, [3]float64{}, "",
			windReply{},
			windReply{}},
		{"player", "left", "p", 6.5, 132.55, 10.5, 6, [3]float64{10.199999988079071, 132.55, 10.5}, "p",
			windReply{impulse: "[0.24338040529882127 0.8680567482740711 0]", motion: "p/ea597fff9f0e"},
			windReply{impulse: "[0.24177507189796085 0.862331059346338 0]", motion: "p/aa597fff9e56"}},
		{"player", "start", "p", 10.5, 132.55, 10.5, 6, [3]float64{}, "",
			windReply{},
			windReply{}},
		{"player", "absent", "unresolved", 6.5, 132.55, 10.5, 6, [3]float64{10.199999988079071, 132.55, 10.5}, "p",
			windReply{impulse: "[0.24338040529882127 0.8680567482740711 0]", motion: "p/ea597fff9f0e"},
			windReply{impulse: "[0.24177507189796085 0.862331059346338 0]", motion: "p/aa597fff9e56"}},
		{"fireball", "through", "p", 6.5, 132.55, 10.5, 6, [3]float64{10, 132.55, 10.5}, "",
			windReply{ball: "[0.621276079032055d,0.6834037165599983d,1.0d] 0.1d"},
			windReply{ball: "[0.607300734536596d,0.6680308369485976d,1.0d] 0.1d"}},
		{"fireball", "inside", "p", 10.5, 132.55, 10.5, 2, [3]float64{}, "",
			windReply{ball: "[0.0d,0.0d,0.0d] 0.0d"},
			windReply{ball: "[0.0d,0.0d,0.0d] 0.0d"}},
		{"both", "playerfirst", "p", 6.5, 132.55, 10.5, 7, [3]float64{12.050000011920929, 132.55, 10.5}, "m0",
			windReply{impulse: "[-0.3159740312061739 0.2181240079335763 0]", motion: "m0/ba2c7fff2f63 m0/ba2c7fff2f63"},
			windReply{impulse: "[-0.5973716337260883 0.4123791264641647 0]", motion: "m0/fa317fff30a3 m0/fa317fff30a3"}},
	})
}

func checkWindShots(t *testing.T, cases []windShot) {
	withEffectiveSpawnServers(t, func(t *testing.T, addr, dir string, save func() error) {
		ctx, cancel := context.WithTimeout(t.Context(), 8*time.Minute)
		defer cancel()
		p := compactSaveOpen(t, ctx, addr, 776, effectiveDriverName)
		defer p.Close()
		d := newRespawnBlockDriver(t, ctx, p)
		d.enter("minecraft:overworld")
		d.require("gamerule mob_drops false", "commands.gamerule.set")
		d.require("gamerule natural_health_regeneration false", "commands.gamerule.set")
		d.require("attribute @s gravity base set 0", "commands.attribute.base_value.set.success")
		d.require("gamemode survival", "commands.gamemode.success.self")
		d.require("time set 18000", "commands.time.set.absolute")
		d.step(d.frozenAge, 65)
		d.frozenAge += 65

		for _, kind := range []string{"wind_charge", "breeze_wind_charge"} {
			for i, c := range cases {
				d.command("fill 8 132 9 12 135 11 air")
				at, scale := "4.5 132 4.5", "1"
				mode := "survival"
				if c.shape == "creative" || c.shape == "spectator" {
					mode = c.shape
				}
				d.command("gamemode " + mode)
				if !d.matches("if entity @s[gamemode=" + mode + "]") {
					t.Fatal("game mode", mode)
				}
				if c.target == "player" || c.target == "both" {
					at = "10.5 132 10.5"
					if c.shape == "pigfirst" {
						at = "12.5 132 10.5"
					}
					if c.shape == "scale" {
						scale = "1.5"
					}
				}
				d.require("attribute @s scale base set "+scale, "commands.attribute.base_value.set.success")
				d.require("tp @s "+at, "commands.teleport.success.location.single")
				d.command("effect give @s instant_health 1 6 true")
				d.step(d.frozenAge, 12)
				d.frozenAge += 12
				if got := windEntityDataVector(t, d.movingBorderDriver, "@s", "Pos"); fmt.Sprintf("%g %g %g", got[0], got[1], got[2]) != at {
					t.Fatalf("trial %d player at %v want %s", i, got, at)
				}
				if c.shape == "behind" || c.shape == "wall" {
					d.require("setblock 11 132 10 bedrock", "commands.setblock.success")
				}
				if c.shape == "before" {
					d.require("setblock 9 132 10 bedrock", "commands.setblock.success")
				}
				ids := map[int32]string{p.EntityID: "p"}
				sels := []string{"@s"}
				if c.target == "fireball" {
					d.summonTracked("fireball", "10.5 132.25 10.5", "{Tags:[\"redirt\"],acceleration_power:0d}")
				}
				if c.target == "pig" || c.target == "both" {
					count := 1
					if c.shape == "second" {
						count = 2
					}
					for j := 0; j < count; j++ {
						tag := fmt.Sprintf("strike%dv%d", i, j)
						extra := ""
						if c.shape == "scale" {
							extra = ",attributes:[{id:\"minecraft:scale\",base:1.5d}]"
						}
						mx := 10.5 + float64(2*j)
						if c.shape == "playerfirst" || c.shape == "inside" && c.target == "both" {
							mx = 12.5
						}
						id := d.summonTracked("pig", fmt.Sprintf("%g 132 10.5", mx), "{Tags:[\""+tag+"\"],NoAI:1b,NoGravity:1b,Silent:1b,PersistenceRequired:1b"+extra+"}")
						ids[id] = fmt.Sprintf("m%d", j)
						sels = append(sels, "@e[tag="+tag+",limit=1]")
					}
				}
				for j, sel := range sels {
					want := "10.0f"
					if j == 0 {
						want = "20.0f"
					}
					if h := d.entityField(sel, "Health"); h != want {
						t.Fatal("initial health", i, sel, h)
					}
				}
				vy, vz := 0., 0.
				if c.shape == "diagonal" {
					vz = 3
				}
				if c.shape == "down" {
					vy = -5
				}
				if c.shape == "up" {
					vy = 3
				}
				cause := int32(-1)
				owner, extra := "", ""
				if c.owner != "" {
					if c.owner == "unresolved" {
						owner = "[I;11,12,13,14]"
					} else {
						for id, key := range ids {
							if key == c.owner {
								cause = id
							}
						}
						if cause < 0 {
							t.Fatalf("trial %d missing shooter %s", i, c.owner)
						}
						sel := "@s"
						if c.owner == "m0" {
							sel = sels[1]
						}
						owner = d.entityField(sel, "UUID")
						if !strings.HasPrefix(owner, "[I;") {
							t.Fatalf("owner UUID %q", owner)
						}
					}
					extra = ",Owner:" + owner
					if strings.HasSuffix(c.shape, "left") {
						extra += ",LeftOwner:1b"
					}
				}
				src := d.summonTracked(kind, fmt.Sprintf("%g %g %g", c.x, c.y, c.z), fmt.Sprintf("{Tags:[\"Strike\"],Motion:[%gd,%gd,%gd],acceleration_power:0d%s}", c.v, vy, vz, extra))
				const shot = "@e[tag=Strike,limit=1]"
				if c.owner != "" {
					if got := d.entityField(shot, "Owner"); got != owner {
						t.Fatalf("trial %d owner %q want %q", i, got, owner)
					}
					if got := d.entityField(shot, "LeftOwner"); (got == "1b") != strings.HasSuffix(c.shape, "left") {
						t.Fatalf("trial %d LeftOwner %s", i, got)
					}
				}
				if v := windEntityDataVector(t, d.movingBorderDriver, shot, "Motion"); v != [3]float64{c.v, vy, vz} {
					t.Fatal(i, "velocity", v)
				}
				want := c.wind
				if kind == "breeze_wind_charge" {
					want = c.breeze
				}
				var seq, motion []string
				var blasts []explodePkt
				read := func(command, key string) []any {
					t.Helper()
					ps := capturePlayCommand(t, p, command, 0x24, server.IDPlayRemoveEntity, server.IDPlayDamageEvent, server.IDPlayEntityMotion)
					for _, q := range ps {
						r := protocol.NewPacketReader(q.Data)
						switch q.ID {
						case 0x24:
							blasts = append(blasts, decodeExplode(t, q.Data))
							seq = append(seq, "blast")
						case server.IDPlayRemoveEntity:
							n, e := r.VarInt()
							if e != nil {
								t.Fatal(e)
							}
							for j := int32(0); j < n; j++ {
								v, e := r.VarInt()
								if e != nil {
									t.Fatal(e)
								}
								if v == src {
									seq = append(seq, "remove")
								}
							}
						case server.IDPlayDamageEvent, server.IDPlayEntityMotion:
							v, e := r.VarInt()
							if e != nil {
								t.Fatal(e)
							}
							id, ok := ids[v]
							if !ok {
								continue
							}
							if q.ID == server.IDPlayDamageEvent {
								if !bytes.Equal(q.Data, damageBodyBB(v, 48, cause, src, nil)) {
									t.Fatalf("trial %d unexpected damage %x", i, q.Data)
								}
								seq = append(seq, "damage "+id)
							} else {
								if len(seq) == 0 || seq[len(seq)-1] != "remove" {
									t.Fatalf("trial %d motion before removal %v", i, seq)
								}
								rest, e := r.Read(r.Remaining())
								if e != nil {
									t.Fatal(e)
								}
								motion = append(motion, fmt.Sprintf("%s/%x", id, rest))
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

				for j, sel := range sels {
					health := "10.0f"
					if j == 0 {
						health = "20.0f"
						if c.victim == "p" {
							health = "19.0f"
						}
					} else if c.victim == fmt.Sprintf("m%d", j-1) {
						health = "9.0f"
					}
					if got := d.entityField(sel, "Health"); got != health {
						t.Errorf("%s trial %d %s health %s want %s", kind, i, sel, got, health)
					}
				}
				expected := ""
				if c.center == [3]float64{} {
					if len(blasts) != 0 {
						t.Errorf("%s trial %d unexpected blast %v", kind, i, blasts)
					}
					if pos := windEntityDataVector(t, d.movingBorderDriver, shot, "Pos"); pos != [3]float64{c.x + c.v, c.y + vy, c.z + vz} {
						t.Fatalf("trial %d miss ended at %v", i, pos)
					}
					if c.owner != "" && (d.entityField(shot, "LeftOwner") != "1b" || d.entityField(shot, "Owner") != owner) {
						t.Fatalf("trial %d flight owner", i)
					}
					d.require("kill "+shot, "commands.kill.success.single")
				} else {
					if len(blasts) != 1 || !d.matches("unless entity "+shot) {
						t.Fatalf("%s trial %d expected one impact, got %v", kind, i, blasts)
					}
					b := blasts[0]
					if [3]float64{b.x, b.y, b.z} != c.center || b.hasKB != (want.impulse != "") || b.hasKB && fmt.Sprint(b.kb) != want.impulse {
						t.Errorf("%s trial %d explosion %+v want center %v push %q", kind, i, b, c.center, want.impulse)
					}
					expected = "blast remove"
					if c.victim != "" {
						expected = "damage " + c.victim + " " + expected
					}
				}
				// Ordering between independent trackers varies with the assigned
				// IDs. Preserve all updates and require each one after removal.
				slices.Sort(motion)
				if c.shape == "down" {
					// A purely vertical shot randomizes the horizontal hurt direction.
					// Both tracker updates must still carry the same full impulse.
					if len(motion) != 2 || motion[0] != motion[1] || !strings.HasPrefix(motion[0], "m0/") {
						t.Fatalf("downward motion %v", motion)
					}
					raw, err := hex.DecodeString(strings.TrimPrefix(motion[0], "m0/"))
					if err != nil {
						t.Fatal(err)
					}
					r := protocol.NewPacketReader(raw)
					x, y, z, err := r.ReadLpVec3()
					wantY := -.7625
					if kind == "breeze_wind_charge" {
						wantY = -.85
					}
					if err != nil || r.Remaining() != 0 || math.Abs(math.Hypot(x, z)-.4) > .0001 || math.Abs(y-wantY) > .0001 {
						t.Fatalf("%s downward velocity %v %v %v (%v)", kind, x, y, z, err)
					}
					motion = nil
				}
				if strings.Join(seq, " ") != expected || strings.Join(motion, " ") != want.motion {
					t.Errorf("%s trial %d got %v %v want %q %q", kind, i, seq, motion, expected, want.motion)
				}
				if c.target == "fireball" {
					const f = "@e[tag=redirt,limit=1]"
					if got := d.entityField(f, "Motion") + " " + d.entityField(f, "acceleration_power"); got != want.ball {
						t.Errorf("%s trial %d fireball %s want %s", kind, i, got, want.ball)
					}
					if c.owner != "" {
						wantOwner := "none"
						if c.center != [3]float64{} {
							wantOwner = owner
						}
						if got := d.entityField(f, "Owner"); got != wantOwner {
							t.Fatalf("trial %d fireball owner %q want %q", i, got, wantOwner)
						}
					}
					d.require("kill "+f, "commands.kill.success.single")
				}
				for j, sel := range sels {
					if j > 0 {
						d.require("tp "+sel+" 3.5 132 15.5", "commands.teleport.success.location.single")
						d.require("kill "+sel, "commands.kill.success.single")
					}
				}
			}
		}
	})
}
