//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// TestJoinWaypointParity checks both receivers before either player moves.
// The first fifteen arrivals and departures occur while world time is fixed.
func TestJoinWaypointParity(t *testing.T) {
	const mate = "LocatorBase"
	// Hex tails start with the location type. A missing tail means silence.
	const here = "0102c4ffffff0f08"
	const spawn = "0108c4ffffff0f08"
	cases := []struct {
		change, newcomer, observer string
		body, gold                 bool
	}{
		{"", here, spawn, true, false},
		{"tp @s -90.5 -60 8.5", "02faffffff0f00", "020000", false, false},
		{"tp @s 600.5 -60 -3.5", "03bfcba7f7", "033fc677be", false, false},
		{"gamemode spectator", "", "033fc677be", false, false},
		{"gamemode survival", "03bfcba7f7", "033fc677be", false, true},
		{"gamerule minecraft:locator_bar false", "", "", false, false},
		{"gamerule minecraft:locator_bar true", "03bfcba7f7", "033fc677be", false, false},
		{"tp @s 2.5 -60 8.5", here, spawn, true, true},
		{"tp @s 408.5 -60 8.5", "03bfc90fdb", "033fc90fdb", false, false},
		{"tp @s -351.5 -60 368.5", "033f490fd8", "03c016cbe5", false, false},
		{"tp @s -341.5 -60 -429.5", "03401dea07", "03bf2c9750", false, false},
		{"tp @s 18.5 -60 438.5", "03bcbe7abf", "03404792e5", false, false},
		{"tp @s 8.5 -60 -324.5", "0340490fdb", "0300000000", false, false},
		{"tp @s 8.5 -60 340.5", "020015", "020000", false, false},
		{"tp @s 2.5 -60 8.5", here, spawn, true, false},
		{"tick unfreeze", here, spawn, true, false},
	}
	waypoint := func(op byte, source, location string, gold bool) string {
		var b protocol.Buffer
		b.Byte(op)
		b.Bool(true)
		b.UUID(server.OfflineUUID(source))
		b.String("minecraft:default")
		b.Bool(gold)
		if gold {
			b.Byte(0xff)
			b.Byte(0xaa)
			b.Byte(0)
		}
		return fmt.Sprintf("wp.%x%s", b.Bytes(), location)
	}
	tg := requireBlackboxFiles(t, map[string]string{
		"gamemode": "survival", "command-spam-threshold-seconds": "0",
		"view-distance": "3", "simulation-distance": "3",
	}, map[string]string{"ops.json": opsJSONFor(mate)}, func(s *server.Server) {
		s.GameMode = server.GameModeSurvival
		s.ViewDistance = 3
	})
	defer tg.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 210*time.Second)
			defer cancel()
			q := compactSaveOpen(t, ctx, host.addr, 776, mate)
			d := &combatClock{t: t, peer: q}
			d.freezeAt(3, 2.5, -60, 8.5, map[[2]int32]bool{{0, 0}: true})
			d.command("gamerule minecraft:respawn_radius 0", "commands.gamerule.set")
			d.command("setworldspawn 8 -60 8", "commands.setworldspawn.success")
			d.command("scoreboard objectives add locTime minecraft.custom:minecraft.play_time", "commands.scoreboard.objectives.add.success")
			d.command("scoreboard objectives setdisplay sidebar locTime", "commands.scoreboard.objectives.display.set")
			d.command("scoreboard players set @s locTime 100", "commands.scoreboard.players.set.success.single")
			d.command("team add locTeam", "commands.team.add.success")
			d.command("team modify locTeam color gold", "")
			d.command("team join locTeam LocTrial4", "")
			d.command("team join locTeam LocTrial7", "")
			var tx int32
			flush := func() {
				t.Helper()
				tx++
				requestEntityDataBB(t, q, tx, q.EntityID)
				readEntityDataBB(t, ctx, q, tx, d.observe)
			}
			d.extra = []int32{0x8a, 0x46, 0x45, server.IDPlaySystemChatCB, server.IDPlayUpdateScore}
			for i, row := range cases {
				if row.change != "" {
					d.command(row.change, "")
				}
				wait := func(n int64) {
					t.Helper()
					if row.change != "tick unfreeze" {
						d.waitPlayerFrames("locTime", n)
						return
					}
					until := d.playerScore("locTime") + n
					deadline := time.Now().Add(10 * time.Second)
					for d.playerScore("locTime") < until {
						if time.Now().After(deadline) {
							t.Fatalf("play time did not reach %d", until)
						}
					}
				}
				wait(3)
				name := fmt.Sprintf("LocTrial%d", i)
				var old, now []string
				var tick int32
				p := compactSaveOpen(t, ctx, host.addr, 776, name)
				capture := func(v *[]string) func(conformance.Packet) {
					return func(f conformance.Packet) {
						r := protocol.NewPacketReader(f.Data)
						emit := func(s string) { *v = append(*v, s) }
						switch f.ID {
						case 0x8a:
							emit(fmt.Sprintf("wp.%x", f.Data))
						case server.IDPlaySetCenterChunk:
							if v == &now {
								emit("center")
							}
						case server.IDPlayContainerContent:
							if v == &now {
								emit("inventory")
							}
						case server.IDPlayPlayerInfoUpdate:
							if len(f.Data) > 0 && f.Data[0]&1 != 0 {
								emit("profile")
							}
						case server.IDPlayPlayerInfoRemove:
							emit("remove")
						case server.IDPlayRemoveEntity:
							n, _ := r.VarInt()
							for range n {
								id, _ := r.VarInt()
								if id == p.EntityID {
									emit("despawn")
								}
							}
						case server.IDPlaySystemChatCB:
							switch chatKey(f.Data) {
							case "multiplayer.player.left":
								emit("left")
							case "multiplayer.player.joined":
								emit("joined")
							}
						case server.IDPlaySpawnEntity:
							id, _ := r.VarInt()
							if id == p.EntityID {
								emit("spawn")
							}
						case server.IDPlayUpdateScore:
							who, _ := r.String()
							obj, _ := r.String()
							value, _ := r.VarInt()
							if who == name && obj == "locTime" {
								if value == 1 {
									emit("frame1")
								}
								if v == &now {
									tick = value
								}
							}
						}
					}
				}
				d.observe = capture(&old)
				arrived := capture(&now)
				for _, f := range p.InitialPackets() {
					arrived(f)
				}
				wait(5)
				flush()
				for tick < 6 {
					f, err := p.ReadPacket(ctx)
					if err != nil {
						t.Fatal(err)
					}
					arrived(f)
				}
				check := func(stage string, got, want []string) {
					t.Helper()
					if !slices.Equal(got, want) {
						t.Fatalf("%s %s got %v want %v", name, stage, got, want)
					}
				}
				a := []string{"profile", "profile", "center"}
				b := []string{"joined", "profile"}
				c := []string{"left"}
				if row.body {
					b = append(b, "spawn")
					c = append(c, "despawn")
				}
				if row.newcomer != "" {
					a = append(a, waypoint(0, mate, row.newcomer, false))
				}
				if row.observer != "" {
					b = append(b, waypoint(0, name, row.observer, row.gold))
					c = append(c, waypoint(1, name, "00", false))
				}
				check("arrival", now, append(a, "inventory", "frame1"))
				check("announcement", old, append(b, "frame1"))
				old = nil
				if err := p.Close(); err != nil {
					t.Fatal(err)
				}
				if _, err := q.WaitPacket(ctx, func(f conformance.Packet) bool { d.observe(f); return f.ID == server.IDPlayPlayerInfoRemove }); err != nil {
					t.Fatal(err)
				}
				wait(3)
				flush()
				check("departure", old, append(c, "remove"))
				d.observe = nil
			}
		})
	}
}
