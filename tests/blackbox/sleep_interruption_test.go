//go:build blackbox

package blackbox

import (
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

// Preserve every position correction, including the separate wake
// before a teleport. The first VarInt is a connection-local receipt ID.
func wakePositionBB(t *testing.T, data []byte) string {
	t.Helper()
	r := protocol.NewPacketReader(data)
	if _, err := r.VarInt(); err != nil {
		t.Fatal(err)
	}
	var v [6]float64
	for i := range v {
		n, err := r.Double()
		if err != nil {
			t.Fatal(err)
		}
		v[i] = n
	}
	yaw, a := r.Float()
	pitch, b := r.Float()
	flags, c := r.Int()
	if a != nil || b != nil || c != nil || r.Remaining() != 0 {
		t.Fatalf("bad wake position %x", data)
	}
	return fmt.Sprintf("pos%v/%g/%g/%d", v, yaw, pitch, flags)
}

func TestSleepInterruptionParity(t *testing.T) {
	withEffectiveSpawnServers(t, func(t *testing.T, addr, world string, save func() error) {
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
		defer cancel()
		p := compactSaveOpen(t, ctx, addr, 776, effectiveDriverName)
		defer p.Close()
		d := movingBorderDriver{t: t, ctx: ctx, client: p}
		cmd := func(c, key string) { t.Helper(); movingBorderReply(t, d.command(c), key) }
		age := prepareFrozenBed(t, &d)
		step := func(n int) { t.Helper(); d.step(age, n); age += int64(n) }
		cmd("tick rate 20", "commands.tick.rate.success")
		cmd("gamerule natural_health_regeneration false", "commands.gamerule.set")
		cmd("gamerule advance_time false", "commands.gamerule.set")
		cmd("gamerule players_sleeping_percentage 100", "commands.gamerule.set")
		cmd("scoreboard objectives add SleepProbe dummy", "commands.scoreboard.objectives.add.success")
		timer := func() int32 {
			t.Helper()
			cmd("execute store result score @s SleepProbe run data get entity @s SleepTimer", "commands.data.entity.query")
			return readEndReturnInteger(t, &d, "scoreboard players get @s SleepProbe", "commands.scoreboard.players.get.success")
		}
		const (
			stand = "pos[9.5 -60 11.5 0 0 0]/-90/0/0"
			snap  = "pos[10.5 -59.3125 11.5 0 0 0]/0/0/0"
			tp    = "commands.teleport.success.location.single"
			mode  = "commands.gamemode.success.self"
			edit  = "commands.setblock.success"
		)
		type outcome int
		const (
			interrupted outcome = iota
			normal
			held
			cleared
			removed
		)
		type trial struct {
			name, command string
			result        outcome
			events        []string
			after         string
		}
		wake := func(more ...string) []string { return append([]string{"leave", "progress", stand}, more...) }
		absent := []string{edit, "leave", "progress", snap}
		for i, q := range []trial{
			{"day", "time set 6000", normal, append([]string{"commands.time.set.absolute"}, wake()...), "Pos:[9.5d,-60.0d,11.5d]"},
			{"relative", "tp @s ~1 ~ ~2", interrupted, wake("pos[1 0 2 0 0 0]/0/0/255", tp), "Pos:[10.5d,-60.0d,13.5d] Rotation:[-90.0f,0.0f]"},
			{"mixed", "tp @s ~1 -60 20.5 ~20 -5", interrupted, wake("pos[1 -60 20.5 0 0 0]/20/-5/41", tp), "Pos:[10.5d,-60.0d,20.5d] Rotation:[-70.0f,-5.0f]"},
			{"keep-look", "tp @s 14.5 -60 15.5", interrupted, wake("pos[14.5 -60 15.5 0 0 0]/0/0/24", tp), "Pos:[14.5d,-60.0d,15.5d] Rotation:[-90.0f,0.0f]"},
			{"absolute", "tp @s 14.5 -60 15.5 0 0", interrupted, wake("pos[14.5 -60 15.5 0 0 0]/0/0/0", tp), "Pos:[14.5d,-60.0d,15.5d] Rotation:[0.0f,0.0f]"},
			{"same-position", "tp @s 10.5 -59.3125 11.5 0 0", interrupted, wake(snap, tp), "Pos:[10.5d,-59.3125d,11.5d]"},
			{"creative", "gamemode creative", held, []string{"mode1", mode}, ""},
			{"survival", "gamemode survival", held, []string{"mode0", mode}, ""},
			{"spectator", "gamemode spectator", interrupted, []string{"progress", "mode3", mode, "leave", stand}, "Pos:[9.5d,-60.0d,11.5d]"},
			{"zero", "damage @s 0 generic", held, nil, "Health:20.0f"},
			{"damage", "damage @s 2 generic", interrupted, wake("damage", "commands.damage.success"), "Health:18.0f"},
			{"repeat", "damage @s 2 generic", interrupted, wake(), "Health:18.0f"},
			{"manual", "", normal, wake(), "Pos:[9.5d,-60.0d,11.5d]"},
			{"clear-bit", "setblock 10 -60 11 red_bed[part=head,facing=south,occupied=false]", cleared, []string{edit}, ""},
			{"replace", "setblock 10 -60 11 blue_bed[part=head,facing=south,occupied=true]", removed, absent, "Pos:[10.5d,-59.3125d,11.5d]"},
			{"head", "setblock 10 -60 11 air", removed, absent, "Pos:[10.5d,-59.3125d,11.5d]"},
			{"foot", "setblock 10 -60 10 air", removed, absent, "Pos:[10.5d,-59.3125d,11.5d]"},
		} {
			t.Logf("check %s", q.name)
			// Damage immunity counts player frames even while the world is frozen.
			// Allow the second bed click to land within the first hit's cooldown.
			switch q.name {
			case "zero":
				// Previous travel is not the input to the damage trials. Establish
				// full health and let any earlier hit immunity expire before entry.
				cmd("tp @s 10.5 -60 9.5 0 0", tp)
				cmd("effect give @s instant_health 1 10 true", "commands.effect.give.success.single")
				step(22)
				cmd("execute if entity @s[nbt={Health:20.0f}]", "commands.execute.conditional.pass_count")
			case "damage":
				cmd("tick rate 5", "commands.tick.rate.success")
			case "manual":
				cmd("tick rate 20", "commands.tick.rate.success")
			}
			cmd("time set 18000", "commands.time.set.absolute")
			cmd("tp @s 10.5 -60 9.5 0 0", tp)
			step(2)
			if got := sleepBedAttempt(t, p, int32(71+i)); !slices.Equal(got, []string{"sleep.skipping_night"}) || !sleepPositionPresent(t, &d) {
				t.Fatalf("%s missing bed entry %v", q.name, got)
			}
			var events []string
			observe := func(pkt conformance.Packet) {
				r := protocol.NewPacketReader(pkt.Data)
				switch pkt.ID {
				case server.IDPlaySyncPos:
					events = append(events, wakePositionBB(t, pkt.Data))
				case server.IDPlaySystemChatCB:
					switch k := chatKey(pkt.Data); k {
					case "sleep.players_sleeping":
						if pkt.Data[len(pkt.Data)-1] != 1 {
							t.Fatal("missing progress overlay")
						}
						events = append(events, "progress")
					case tp, mode, edit, "commands.damage.success", "commands.time.set.absolute", "sleep.skipping_night", "sleep.not_possible":
						events = append(events, k)
					}
				case server.IDPlayDamageEvent:
					events = append(events, "damage")
				case server.IDPlayEntityAnimation:
					id, e := r.VarInt()
					anim, u := r.Byte()
					if e == nil && u == nil && id == p.EntityID && anim == 2 && r.Remaining() == 0 {
						events = append(events, "leave")
					}
				case server.IDPlayGameEvent:
					id, e := r.Byte()
					v, u := r.Float()
					if e == nil && u == nil && id == 3 && r.Remaining() == 0 {
						events = append(events, fmt.Sprintf("mode%g", v))
					}
				}
			}
			if q.command == "" {
				sendBedWake(t, p)
			} else if err := p.Command(q.command); err != nil {
				t.Fatal(err)
			}
			wantSleep := q.result == held || q.result == cleared
			deadline, stop := context.WithTimeout(ctx, 8*time.Second)
			for poll := 0; ; poll++ {
				if err := p.Command("data get entity @s sleeping_pos"); err != nil {
					t.Fatal(err)
				}
				var response []conformance.Packet
				err := compactSaveFence(deadline, p, fmt.Sprintf("wake-%d-%d", i, poll), func(pkt conformance.Packet) {
					observe(pkt)
					if pkt.ID == server.IDPlaySystemChatCB {
						response = append(response, pkt)
					}
				})
				if err != nil {
					stop()
					t.Fatalf("%s events %v: %v", q.name, events, err)
				}
				if active := readSleepingPosition(t, response); active == wantSleep && len(events) >= len(q.events) {
					break
				}
				if wantSleep {
					stop()
					t.Fatalf("%s did not stay asleep, events %v", q.name, events)
				}
				time.Sleep(20 * time.Millisecond)
			}
			stop()
			if !slices.Equal(events, q.events) {
				t.Errorf("%s got %v want %v", q.name, events, q.events)
			}
			ticks := timer()
			if (q.result == interrupted || q.result == removed) && ticks != 0 {
				t.Errorf("%s interrupted timer %d", q.name, ticks)
			}
			if q.result == normal && ticks != 0 && (ticks < 100 || ticks > 109) {
				t.Errorf("%s normal wake timer %d", q.name, ticks)
			}
			if wantSleep {
				step(2)
				if !sleepPositionPresent(t, &d) || timer() == 0 {
					t.Fatalf("%s did not stay asleep across updates", q.name)
				}
			}
			if q.after != "" {
				// Query the live typed fields independently of the command reply.
				// In particular, relative movements must land at the pose that the
				// client obtains by applying both of the preceding corrections.
				for _, field := range strings.Fields(q.after) {
					name, want, ok := strings.Cut(field, ":")
					if !ok {
						t.Fatal(q.name, field)
					}
					// Daylight and spectator entry can wake on a player update. Its
					// correction can arrive one frame before the live Pos is published.
					// Permit only that precise transition, never a different landing.
					until := time.Now().Add(3 * time.Second)
					for {
						args := movingBorderReply(t, d.command("data get entity @s "+name), "commands.data.entity.query")
						if len(args) != 2 {
							t.Fatalf("%s %s got %#v", q.name, name, args)
						}
						got := strings.ReplaceAll(playerRotationTextBB(args[1]), " ", "")
						if got == want {
							break
						}
						if name == "Pos" && (q.name == "day" || q.name == "spectator") && got == "[10.5d,-59.3125d,11.5d]" && time.Now().Before(until) {
							time.Sleep(20 * time.Millisecond)
							continue
						}
						t.Errorf("%s %s=%q want %q", q.name, name, got, want)
						break
					}
				}
			}
			for j, half := range []string{"foot", "head"} {
				block := fmt.Sprintf("red_bed[part=%s,occupied=%t]", half, q.result == held)
				if q.result == removed {
					block = "air"
				}
				cmd(fmt.Sprintf("execute if block 10 -60 %d %s", 10+j, block), "commands.execute.conditional.pass")
			}
			d.expectAge(age)
			if wantSleep {
				sendBedWake(t, p)
				waitForSleepExit(t, &d, age)
			}
			if strings.HasPrefix(q.command, "gamemode ") {
				cmd("gamemode adventure", mode)
			}
			if q.result == removed {
				cmd("setblock 10 -60 10 red_bed[part=foot,facing=south,occupied=false]", edit)
				cmd("setblock 10 -60 11 red_bed[part=head,facing=south,occupied=false]", edit)
			}
		}
	})
}
