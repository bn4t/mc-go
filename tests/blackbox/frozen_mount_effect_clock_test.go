package blackbox

import (
	"bytes"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// Read the player's clock, the world's clock and both bodies in one
// function. A command round trip can span zero or many player frames.
type mountedClockBB struct {
	*combatClock
	worldStart int64
	addr       string
}

func withMountedClockBB(t *testing.T, start string, check func(*mountedClockBB)) {
	t.Helper()
	dir := t.TempDir()
	files := map[string]string{"ops.json": opsJSONFor("SeatClock", "SeatWatch")}
	sample := `execute store result storage seat:probe state.frame int 1 run scoreboard players get SeatClock Trip
execute store result storage seat:probe state.game long 1 run time query gametime
data modify storage seat:probe state.counter set from entity @e[tag=seat,limit=1] TimeInOverworld
data modify storage seat:probe state.health set from entity @e[tag=seat,limit=1] Health
data modify storage seat:probe state.effects set from entity @e[tag=seat,limit=1] active_effects
data modify storage seat:probe state.control set from entity @e[tag=free,limit=1] TimeInOverworld
`
	pack := map[string]string{"pack.mcmeta": `{"pack":{"description":"mounted clock","min_format":107,"max_format":107}}`}
	for fn, action := range map[string]string{"sample": "", "start": start, "arm": "effect give @e[tag=seat,limit=1] regeneration infinite 0", "leave": "ride SeatClock dismount"} {
		pack["data/seat/function/"+fn+".mcfunction"] = action + "\ndata modify storage seat:probe state set value {phase:\"" + fn + "\"}\n" + sample
	}
	for p, b := range pack {
		rel := "datapacks/seat/" + p
		files["world/"+rel] = b
		dst := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dst, []byte(b), 0644); err != nil {
			t.Fatal(err)
		}
	}
	targets := requireBlackboxFiles(t, map[string]string{"gamemode": "creative", "view-distance": "4", "command-spam-threshold-seconds": "0"}, files, func(s *server.Server) { s.GameMode = server.GameModeCreative; s.ViewDistance = 4; s.WorldDir = dir })
	defer targets.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			c := &combatClock{t: t, peer: openChatTestPeer(t, host.addr, "SeatClock")}
			c.freezeAt(4, .5, -50, 15.5, map[[2]int32]bool{{-1, 0}: true, {0, 0}: true, {-1, 1}: true, {0, 1}: true})
			c.command("gamerule minecraft:spawn_mobs false", "commands.gamerule.set")
			c.command("difficulty normal", "")
			c.command("scoreboard objectives add Trip minecraft.custom:minecraft.play_time", "commands.scoreboard.objectives.add.success")
			c.waitForEntityTicks([2]int32{0, 0})
			c.command(`summon piglin 8.5 -50 8.5 {Tags:["free"],NoGravity:1b,TimeInOverworld:268,PersistenceRequired:1b}`, "commands.summon.success")
			check(&mountedClockBB{c, c.age, host.addr})
		})
	}
}

func (c *mountedClockBB) sample(fn string) (int, map[string]any) {
	c.t.Helper()
	c.command("function seat:"+fn, "")
	a := c.command("data get storage seat:probe state", "commands.data.storage.query")
	if len(a) != 2 {
		c.t.Fatalf("missing result %v", a)
	}
	r := snbtReader{s: mobKBComponentTextBB(a[1])}
	m, _ := r.value().(map[string]any)
	frame, ok := m["frame"].(float64)
	if r.truncated || !ok || frame < 1 || m["phase"] != fn || m["game"] != float64(c.age) || m["control"] != float64(268+c.age-c.worldStart) {
		c.t.Fatalf("invalid %s snapshot at world %d + %d: %v", fn, c.worldStart, c.age-c.worldStart, m)
	}
	return int(frame), m
}

// Count the frames from the action, including both kinds of player
// frame. After the dismount only world steps should advance the body.
func (c *mountedClockBB) follow(end int, check func(ticks int, state map[string]any)) {
	c.t.Helper()
	first, m := c.sample("start")
	check(0, m)
	last := first
	poll := func(target int, checkTicks func(int) int) {
		deadline := time.Now().Add(15 * time.Second)
		for last < target {
			if time.Now().After(deadline) {
				c.t.Fatalf("player frame %d did not reach %d", last, target)
			}
			// Throttle repeated command pairs. Only play_time measures progress.
			time.Sleep(20 * time.Millisecond)
			frame, m := c.sample("sample")
			if frame < last {
				c.t.Fatalf("frame %d after %d", frame, last)
			}
			last = frame
			check(checkTicks(frame), m)
		}
	}
	elapsed := func(frame int) int { return frame - first }
	poll(first+5, elapsed)
	c.advance(1)
	poll(first+end-10, elapsed)
	c.advance(1)
	poll(max(last+2, first+end), elapsed)
	exit, m := c.sample("leave")
	if exit < last {
		c.t.Fatalf("exit frame %d after %d", exit, last)
	}
	check(exit-first, m)
	last = exit
	poll(exit+5, func(int) int { return exit - first })
	c.advance(1)
	_, m = c.sample("sample")
	check(exit-first+1, m)
	c.t.Logf("mounted for %d player frames with two world steps, detached for %d more frames then one world step", exit-first, last-exit)
}

type rideEffectBB struct{ amp, duration, hidden int }

func (c *mountedClockBB) checkEffects(m map[string]any, want map[string]rideEffectBB) {
	c.t.Helper()
	got := map[string]rideEffectBB{}
	list, ok := m["effects"].([]any)
	if !ok && m["effects"] != nil {
		c.t.Fatalf("bad effects %v", m)
	}
	for _, entry := range list {
		row, _ := entry.(map[string]any)
		name, _ := row["id"].(string)
		dur, present := row["duration"].(float64)
		var amp, hidden float64
		if a, ok := row["amplifier"]; ok {
			if amp, ok = a.(float64); !ok || amp == 0 {
				c.t.Fatalf("invalid amplifier %v", row)
			}
		}
		if h, ok := row["hidden_effect"]; ok {
			details, _ := h.(map[string]any)
			hidden, ok = details["duration"].(float64)
			if !ok || len(details) != 2 || details["show_icon"] != float64(1) {
				c.t.Fatalf("invalid hidden effect %v", row)
			}
		}
		if present != (dur != 0) || row["show_icon"] != float64(1) {
			c.t.Fatalf("bad effect %v", row)
		}
		got[name] = rideEffectBB{int(amp), int(dur), int(hidden)}
	}
	if len(list) != len(want) || !maps.Equal(got, want) {
		c.t.Fatalf("got effects %v want %v at %v", got, want, m)
	}
}

func TestFrozenMountedEffectsParity(t *testing.T) {
	checkFrozenMountEffectsBB(t, false)
}
func TestFrozenMountedInfiniteParity(t *testing.T) {
	checkFrozenMountEffectsBB(t, true)
}

func checkFrozenMountEffectsBB(t *testing.T, infinite bool) {
	withMountedClockBB(t, "ride SeatClock mount @e[tag=seat,limit=1]", func(c *mountedClockBB) {
		t := c.t
		var mount int32
		seats := server.LatestVersion().IDs.PlaySetPassengers
		c.extra = []int32{seats, server.IDPlayUpdateMobEffect, server.IDPlayRemoveMobEffect}
		// The map order of simultaneous effects is unspecified. Keep the
		// mount/exit brackets and every payload, including the hidden resume.
		stage := 0
		var packets [2][]string
		c.observe = func(p conformance.Packet) {
			switch p.ID {
			case server.IDPlaySpawnEntity:
				a, ok := fwDecodeSpawn(fwPkt{id: p.ID, data: p.Data})
				if !ok {
					t.Fatal("bad spawn")
				}
				if name, _ := server.EntityTypeName(a.typ); name == "piglin" && a.x == 5.5 && a.y == -50 && a.z == 8.5 {
					if mount != 0 {
						t.Fatal("duplicate mount")
					}
					mount = a.eid
				}
			case server.IDPlayUpdateMobEffect, server.IDPlayRemoveMobEffect:
				if stage > 1 {
					t.Fatalf("effect after exit %x", p.Data)
				}
				packets[stage] = append(packets[stage], fmt.Sprintf("%x:%x", p.ID, p.Data))
			case seats:
				var b protocol.Buffer
				b.VarInt(mount)
				if stage == 0 {
					b.VarInt(1)
					b.VarInt(c.peer.EntityID)
				} else {
					b.VarInt(0)
				}
				if mount == 0 || stage > 1 || !bytes.Equal(p.Data, b.Bytes()) {
					t.Fatalf("seats at phase %d got %x want %x", stage, p.Data, b.Bytes())
				}
				stage++
			}
		}
		effects := `{id:"minecraft:regeneration",amplifier:1,duration:113},{id:"minecraft:speed",duration:22,amplifier:1,hidden_effect:{duration:50}}`
		if infinite {
			effects = `{id:"minecraft:regeneration",amplifier:2,duration:-1},{id:"minecraft:instant_health",duration:0},{id:"minecraft:night_vision",duration:1}`
		}
		c.command(`summon piglin 5.5 -50 8.5 {NoAI:1b,NoGravity:1b,Tags:["seat"],Health:6f,active_effects:[`+effects+`,{id:"minecraft:luck",duration:200}],TimeInOverworld:268,PersistenceRequired:1b}`, "commands.summon.success")
		c.follow(65, func(n int, m map[string]any) {
			t.Helper()
			if n >= 110 {
				t.Fatalf("missed uncapped window at tick %d", n)
			}
			want := map[string]rideEffectBB{"minecraft:luck": {0, 200 - n, 0}}
			health := 6
			if infinite {
				health += n / 12
				want["minecraft:regeneration"] = rideEffectBB{2, -1, 0}
				if n == 0 {
					want["minecraft:night_vision"] = rideEffectBB{0, 1, 0}
					want["minecraft:instant_health"] = rideEffectBB{}
				}
			} else {
				// 113 remaining: the first multiple of 25 is 100, on tick 14.
				health += min(4, (n+11)/25)
				want["minecraft:regeneration"] = rideEffectBB{1, 113 - n, 0}
				if n < 22 {
					want["minecraft:speed"] = rideEffectBB{1, 22 - n, 50 - n}
				} else if n < 50 {
					want["minecraft:speed"] = rideEffectBB{0, 50 - n, 0}
				}
			}
			if m["counter"] != float64(268) || m["health"] != float64(health) {
				t.Fatalf("tick %d want health %d and AI disabled, got %v", n, health, m)
			}
			c.checkEffects(m, want)
		})
		if mount == 0 || stage != 2 {
			t.Fatalf("mount %d reached stage %d", mount, stage)
		}
		update := func(id, amp, dur int32) string {
			var b protocol.Buffer
			b.VarInt(mount)
			b.VarInt(id)
			b.VarInt(amp)
			b.VarInt(dur)
			b.Byte(6)
			return fmt.Sprintf("%x:%x", server.IDPlayUpdateMobEffect, b.Bytes())
		}
		remove := func(id int32) string {
			var b protocol.Buffer
			b.VarInt(mount)
			b.VarInt(id)
			return fmt.Sprintf("%x:%x", server.IDPlayRemoveMobEffect, b.Bytes())
		}
		want := [2][]string{{update(9, 1, 113), update(0, 1, 22), update(25, 0, 200)}, {update(0, 0, 28), remove(0), remove(9), remove(25)}}
		if infinite {
			want = [2][]string{{update(9, 2, -1), update(5, 0, 0), update(15, 0, 1), update(25, 0, 200)}, {remove(5), remove(15), remove(9), remove(25)}}
		}
		for i, got := range packets {
			// Only the two initial expiries and the two exit removals can trade places.
			if i == 0 {
				slices.Sort(got)
				slices.Sort(want[i])
			} else if len(got) == 4 {
				if infinite {
					slices.Sort(got[:2])
					slices.Sort(want[i][:2])
				}
				slices.Sort(got[2:])
				slices.Sort(want[i][2:])
			}
			if !slices.Equal(got, want[i]) {
				t.Fatalf("phase %d packets %v want %v", i, got, want[i])
			}
		}
	})
}
