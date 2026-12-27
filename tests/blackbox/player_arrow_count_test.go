//go:build blackbox

package blackbox

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

type playerArrowCaseBB struct {
	duration, extra, update, hp, fields string
}

// Check private effect packets separately from the metadata shared
// by the target and a player who starts tracking after the first hit.
func TestSpectralArrowPlayerParity(t *testing.T) {
	playerArrowTraceBB(t, "spectral_arrow", "0000400903419000000a11011cff94a0610c010110007fff", []playerArrowCaseBB{
		{"-1", "", "84=1700ffffffff0f0e", "hp(18)", "0000400903419000000a11011cff94a0610c0101ff"},
		{"4", "", "84=1700040e", "hp(16)", "0000400903418000000a11011cff94a0610c0102ff"},
		{"1", "", "84=1700010e", "hp(14)", "0903416000000c0103ff"},
		{"0", "", "84=1700000e", "hp(12)", "0903414000000c0104ff"},
		{"-2", "", "84=1700feffffff0f0e", "hp(10)", "0903412000000c0105ff"},
		{"-1", "", "84=1700ffffffff0f0e", "hp(8)", "0000400903410000000a11011cff94a0610c0106ff"},
		{"-1", ",PierceLevel:1b", "84=1700ffffffff0f0e", "hp(6)", "000040090340c000000a11011cff94a061ff"},
		{"200", ",damage:0d", "", "", ""},
	})
}

func TestPlayerArrowCountParity(t *testing.T) {
	playerArrowTraceBB(t, "arrow", "0903419000000c010110007fff", []playerArrowCaseBB{
		{hp: "hp(18)", fields: "0903419000000c0101ff"},
		{extra: ",PierceLevel:1b", hp: "hp(16)", fields: "090341800000ff"},
		{hp: "hp(14)", fields: "0903416000000c0102ff"},
		{extra: ",damage:0d"},
		{hp: "hp(12)", fields: "0903414000000c0103ff"},
	})
}

func playerArrowTraceBB(t *testing.T, kind, pairing string, cases []playerArrowCaseBB) {
	t.Helper()
	targets := requireBlackboxFiles(t, map[string]string{
		"view-distance":                  "3",
		"command-spam-threshold-seconds": "0",
		"difficulty":                     "normal",
	}, map[string]string{"ops.json": opsJSONFor("PinOwner", "PinWatcher")}, func(s *server.Server) { s.ViewDistance = 3 })
	defer targets.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			peer := openChatTestPeer(t, host.addr, "PinOwner")
			c := &combatClock{t: t, peer: peer, receiptTimeout: 20 * time.Second}
			c.freezeAt(3, 8.5, 136, 6.5, map[[2]int32]bool{{0, 0}: true})
			c.capture("gamemode creative @s")
			c.command("gamerule minecraft:spawn_mobs false", "commands.gamerule.set")
			c.command("gamerule minecraft:mob_drops false", "commands.gamerule.set")
			c.command("gamerule minecraft:natural_health_regeneration false", "commands.gamerule.set")
			c.command("time set 18000", "commands.time.set.absolute")
			c.command("difficulty hard", "commands.difficulty.success")
			c.command("fill 0 135 0 15 135 15 stone", "commands.fill.success")
			c.capture("kill @e[type=!player]")
			c.waitForEntityTicks([2]int32{0, 0})
			c.command("tick rate 40", "commands.tick.rate.success")
			c.extra = append(c.extra, server.IDPlayDamageEvent, server.IDPlaySetHealth)
			c.command("scoreboard objectives add PClock minecraft.custom:minecraft.play_time", "commands.scoreboard.objectives.add.success")
			c.waitForPlayerClock("PClock")
			c.command("gamemode survival @s", "commands.gamemode.success.self")
			c.advance(20)
			c.waitPlayerFrames("PClock", 3)
			var victim, viewer []string
			var shot int32
			observe := func(list *[]string) func(conformance.Packet) {
				return func(p conformance.Packet) {
					r := protocol.NewPacketReader(p.Data)
					switch p.ID {
					case server.IDPlayDamageEvent, server.IDPlayEntityMetadata:
						id, err := r.VarInt()
						if err != nil {
							t.Fatal("entity id", err)
						}
						if id != peer.EntityID {
							return
						}
						if p.ID == server.IDPlayDamageEvent {
							typ, a := r.VarInt()
							cause, b := r.VarInt()
							direct, d := r.VarInt()
							pos, e := r.Bool()
							if a != nil || b != nil || d != nil || e != nil || typ != 0 || shot <= 0 || cause != shot+1 || direct != shot+1 || pos || r.Remaining() != 0 {
								t.Fatal("damage", shot, p.Data)
							}
							*list = append(*list, "hit")
						} else {
							b, _ := r.Read(r.Remaining())
							*list = append(*list, fmt.Sprintf("%x", b))
						}
					case server.IDPlaySpawnEntity:
						sp, ok := dfDecodeSpawn(p.Data)
						if !ok {
							t.Fatal("spawn", p.Data)
						}
						if sp.eid == peer.EntityID {
							*list = append(*list, "paired")
						}
						if list == &victim && sp.typ == mustEType(t, kind) {
							if sp.data != 0 || shot != 0 {
								t.Fatal("unexpected arrow", sp, shot)
							}
							shot = sp.eid
						}
					case server.IDPlayUpdateMobEffect, server.IDPlayRemoveMobEffect:
						n, err := r.VarInt()
						if err != nil {
							t.Fatal(err)
						}
						if n == peer.EntityID {
							b, _ := r.Read(r.Remaining())
							*list = append(*list, fmt.Sprintf("%x=%x", p.ID, b))
						}
					case server.IDPlaySetHealth:
						h, err := r.Float()
						if err != nil {
							t.Fatal("health", err)
						}
						*list = append(*list, fmt.Sprintf("hp(%g)", h))
					}
				}
			}
			c.observe = observe(&victim)
			var late *combatClock

			c.extra = append(c.extra, server.IDPlayUpdateMobEffect, server.IDPlayRemoveMobEffect)
			const removed = "4e=17"
			const off = "0000000a1100ff"
			check := func(stage string, want, other []string) {
				t.Helper()
				if !slices.Equal(victim, want) || !slices.Equal(viewer, other) {
					t.Fatalf("%s target %v want %v, observer %v want %v", stage, victim, want, viewer, other)
				}
				victim = nil
				viewer = nil
			}
			before, after := int64(2), int64(3)
			if kind == "spectral_arrow" {
				before, after = 5, 9
			}
			for i, tc := range cases {
				if tc.duration != "" {
					c.capture("effect clear @s")
				}
				c.command("tp @s 8.5 136 6.5 0 0", "commands.teleport.success.location.single")
				if err := peer.Move(8.5, 136, 6.5, 0, 0, true); err != nil {
					t.Fatal(err)
				}
				c.advance(15)
				c.waitPlayerFrames("PClock", before)
				if late != nil {
					late.now()
				}
				check("before next shot", nil, nil)
				shot = 0
				tag := tc.extra
				if tc.duration != "" {
					tag += ",Duration:" + tc.duration
				}
				c.command("summon "+kind+" 8.5 136.4 5.75 {Motion:[0d,0d,1d]"+tag+"}", "commands.summon.success")
				c.advance(1)
				c.waitPlayerFrames("PClock", after)
				if late != nil {
					late.now()
				}
				if shot <= 0 {
					t.Fatal(i, "missing arrow")
				}
				var want, other []string
				if tc.hp != "" {
					want = []string{"hit"}
					if tc.update != "" {
						want = append(want, tc.update)
					}
					if tc.duration == "1" || tc.duration == "0" || tc.duration == "-2" {
						want = append(want, removed)
					}
					want = append(want, tc.hp, tc.fields)
					if late != nil {
						other = []string{"hit", tc.fields}
					}
					if tc.duration == "4" {
						want = append(want, removed, off)
						other = append(other, off)
					}
				}
				check("hit "+tc.duration+tc.extra, want, other)
				if i == 0 {
					// A new tracker sees current fields, including the existing
					// arrow, without making the target repeat that update.
					c.command("gamerule minecraft:respawn_radius 0", "commands.gamerule.set")
					c.command("setworldspawn 10 136 10", "commands.setworldspawn.success")
					c.command("tp @s 264.5 136 6.5 0 0", "commands.teleport.success.location.single")
					if err := peer.Move(264.5, 136, 6.5, 0, 0, true); err != nil {
						t.Fatal(err)
					}
					watcher := openChatTestPeer(t, host.addr, "PinWatcher")
					late = &combatClock{t: t, peer: watcher, receiptTimeout: 20 * time.Second}
					late.freezeAt(3, 11.5, 136, 10.5, map[[2]int32]bool{{0, 0}: true})
					late.extra = []int32{server.IDPlayDamageEvent, server.IDPlayUpdateMobEffect, server.IDPlayRemoveMobEffect}
					late.observe = observe(&viewer)
					c.command("tp @s 8.5 136 6.5 0 0", "commands.teleport.success.location.single")
					if err := peer.Move(8.5, 136, 6.5, 0, 0, true); err != nil {
						t.Fatal(err)
					}
					for n := 0; n < 20 && len(viewer) < 2; n++ {
						c.advance(2)
						late.now()
					}

					check("new tracker", nil, []string{"paired", pairing})
				}
				if tc.duration == "-1" {
					c.capture("effect clear @s")
					c.waitPlayerFrames("PClock", 4)
					late.now()
					check("clear permanent effect", []string{removed, off}, []string{off})
				}
				c.capture("kill @e[type=" + kind + "]")
			}
			if kind == "arrow" {
				c.command("tick rate 100", "commands.tick.rate.success")
				// A player receives living ticks while the rest of the world is frozen.
				c.waitPlayerFrames("PClock", 610)
				late.now()
				check("frozen player and observer", []string{"0c0102ff"}, []string{"0c0102ff"})
			}
		})
	}
}
