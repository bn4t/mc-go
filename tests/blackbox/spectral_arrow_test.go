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

// Observe the victim throughout each command and tick reply. Two
// frozen player frames flush the tracker without aging the effect.
func spectralVictimBB(t *testing.T, c *combatClock, i int, tag string) func(...string) {
	t.Helper()
	var body int32
	var md []string
	c.observe = func(p conformance.Packet) {
		switch p.ID {
		case server.IDPlaySpawnEntity:
			sp, ok := dfDecodeSpawn(p.Data)
			if !ok {
				t.Fatal("spawn", p.Data)
			}
			if sp.typ == mustEType(t, "villager") {
				body = sp.eid
			}
		case server.IDPlayEntityMetadata:
			r := protocol.NewPacketReader(p.Data)
			n, err := r.VarInt()
			if err != nil {
				t.Fatal("metadata", err)
			}
			if n == body && n > 0 {
				b, _ := r.Read(r.Remaining())
				md = append(md, fmt.Sprintf("%x", b))
			}
		}
	}
	check := func(want ...string) {
		t.Helper()
		c.waitPlayerFrames("OutlineClock", 2)
		if !slices.Equal(md, want) {
			t.Fatalf("case %d metadata %v want %v", i, md, want)
		}
		md = nil
	}
	c.command("summon villager 8.5 136 8.5 {Tags:[OutlineBody],"+tag+"NoAI:1b,NoGravity:1b,Silent:1b}", "commands.summon.success")
	c.advance(2)
	c.waitPlayerFrames("OutlineClock", 2)
	if body <= 0 {
		t.Fatal(i, "no victim")
	}
	md = nil
	return check
}

func TestSpectralArrowDurationParity(t *testing.T) {
	withContactClockBB(t, func(t *testing.T, c *combatClock) {
		c.command("tick rate 40", "commands.tick.rate.success")
		c.command("scoreboard objectives add OutlineClock minecraft.custom:minecraft.play_time", "commands.scoreboard.objectives.add.success")
		c.waitForPlayerClock("OutlineClock")
		const victim = "@e[tag=OutlineBody,limit=1]"
		const shot = "@e[tag=OutlineArrow,limit=1]"
		const hit = "0000400903419000000a11011cff94a0610c0101ff"
		const clear = "0000000a1100ff"
		const fx = "active_effects"
		field := reboundFieldBB(t, c)
		for i, l := range []struct {
			arrow, edit, body string
			ticks             int32
			packet            string
		}{
			{"", "", "", 200, hit},
			{"Duration:3,", "", "", 3, hit},
			{"Duration:0,", "", "", 0, hit},
			{"Duration:-1,", "", "", -1, hit},
			{"Duration:-2,", "", "", -2, hit},
			{"Duration:2.99d,", "", "", 2, hit},
			{"Duration:-.1d,", "", "", -1, hit},
			{"Duration:1,", "", "", 1, hit},
			{"Duration:10,", "{Duration:3}", "", 3, hit},
			{"", "{Duration:0}", "", 0, hit},
			{"Duration:65539,", "", "", 65539, hit},
			{"Duration:2147483651L,", "", "", -2147483645, hit},
			{"Duration:\"bad\",", "", "", 200, hit},
			{"Duration:3,damage:0d,", "", "", 3, "0000400a11011cff94a0610c0101ff"},
			{"Duration:3,PierceLevel:1b,", "", "", 3, "0000400903419000000a11011cff94a061ff"},
			{"Duration:3,", "", "Glowing:1b,", 3, "0903419000000a11011cff94a0610c0101ff"},
			{"Duration:8,", "", "Invulnerable:1b,", 8, ""},
		} {
			check := spectralVictimBB(t, c, i, l.body)
			c.command("summon spectral_arrow 8.5 136.3 7.75 {Tags:[OutlineArrow],"+l.arrow+"Motion:[0d,0d,1d]}", "commands.summon.success")
			if l.edit != "" {
				c.capture("data merge entity " + shot + " " + l.edit)
			}
			if got := field(shot, "Duration"); got != fmt.Sprint(l.ticks) {
				t.Fatal(i, "duration", got)
			}
			c.advance(1)
			if l.packet == "" {
				check()
				if field(victim, "Health") != "20.0f" || field(shot, "Duration") != "8" {
					t.Fatal("rejected hit", i)
				}
				c.command("data get entity "+victim+" "+fx, "arguments.nbtpath.nothing_found")
			} else {
				check(l.packet)
				show := func(duration int32) {
					t.Helper()
					remain := ""
					if duration != 0 {
						remain = fmt.Sprintf("duration:%d,", duration)
					}
					relData(t, c, "data get entity "+victim+" "+fx, "[{"+remain+"show_icon:1b,id:\"minecraft:glowing\"}]")
				}
				show(l.ticks)
				if l.body != "" {
					relData(t, c, "data get entity "+victim+" Glowing", "1b")
				} else {
					c.command("data get entity "+victim+" Glowing", "arguments.nbtpath.nothing_found")
				}
				if l.ticks == -1 || l.ticks > 1000 {
					c.advance(7)
					check()
					if l.ticks == -1 {
						show(-1)
					} else {
						show(l.ticks - 7)
					}
				} else {
					if l.ticks > 1 {
						c.advance(int64(l.ticks) - 1)
						check()
						show(1)
					}
					c.advance(1)
					if l.body != "" {
						check("0a1100ff")
						relData(t, c, "data get entity "+victim+" Glowing", "1b")
					} else {
						check(clear)
					}
					c.command("data get entity "+victim+" "+fx, "arguments.nbtpath.nothing_found")
				}
			}
			c.observe = nil
			c.capture("kill @e[type=!player,distance=..64]")
			c.advance(21)
		}
	})
}

func TestSpectralArrowMergeParity(t *testing.T) {
	withContactClockBB(t, func(t *testing.T, c *combatClock) {
		c.command("tick rate 40", "commands.tick.rate.success")
		c.command("scoreboard objectives add OutlineClock minecraft.custom:minecraft.play_time", "commands.scoreboard.objectives.add.success")
		c.waitForPlayerClock("OutlineClock")
		const victim = "@e[tag=OutlineBody,limit=1]"
		const shot = "@e[tag=OutlineArrow,limit=1]"

		const unchanged = "0903419000000c0101ff"
		const refreshed = "0903419000000a11011cff94a0610c0101ff"
		const visible = "0903419000000a11011cff94a0610b08000c0101ff"
		const promote = "0a11011cff94a061ff"
		const clear = "0000000a1100ff"
		field := reboundFieldBB(t, c)
		// The first two steps settle the villager. The third contains the hit.
		for i, tc := range []struct {
			shot, prior   int
			flags         string
			after, hidden int
			update        string
		}{
			{4, 9, "", 6, 0, unchanged},
			{8, 5, ",amplifier:1b", 2, 8, unchanged},
			{-1, 5, "", -1, 0, refreshed},
			{4, -1, "", -1, 0, unchanged},
			{3, 10, ",show_particles:0b", 7, 0, visible},
			{12, 5, "", 12, 0, refreshed},
			{2, 5, "", 2, 0, unchanged},
			{1, 3, "", 1, 0, refreshed},
			{3, 3, "", 3, 0, refreshed},
			{-8, 5, "", 2, 0, unchanged},
			{0, 6, "", 3, 0, unchanged},
			{-1, 5, ",amplifier:1b", 2, -1, unchanged},
			{4, 5, ",ambient:1b", 4, 0, visible},
		} {
			check := spectralVictimBB(t, c, i, fmt.Sprintf("active_effects:[{id:glowing,duration:%d%s}],", tc.prior, tc.flags))
			const data = "data get entity " + victim + " active_effects"
			before := tc.prior
			if before > 0 {
				before -= 2
			}
			relData(t, c, data+"[0].duration", fmt.Sprint(before))
			c.command(fmt.Sprintf("summon spectral_arrow 8.5 136.3 7.75 {Tags:[OutlineArrow],Duration:%d,Motion:[0d,0d,1d]}", tc.shot), "commands.summon.success")
			if field(shot, "Duration") != fmt.Sprint(tc.shot) {
				t.Fatal("duration", tc)
			}
			check()
			for step := 0; step <= 4; step++ {
				c.advance(1)
				left := tc.after
				if left > 0 {
					left = max(0, left-step)
				}
				hidden := tc.hidden
				if hidden > 0 {
					hidden -= step
				}
				if tc.hidden != 0 && step >= tc.after {
					left = hidden
					hidden = 0
				}
				switch {
				case step == 0:
					check(tc.update)
				case tc.hidden != 0 && step == tc.after:
					check(promote)
				case tc.hidden == 0 && step == tc.after:
					check(clear)
				default:
					check()
				}
				if left == 0 {
					c.command(data, "arguments.nbtpath.nothing_found")
					continue
				}
				extra := ""
				if hidden != 0 {
					extra = fmt.Sprintf("hidden_effect:{duration:%d,show_icon:1b},amplifier:1b,", hidden)
				}
				relData(t, c, data, fmt.Sprintf("[{duration:%d,show_icon:1b,%sid:\"minecraft:glowing\"}]", left, extra))
			}
			c.observe = nil
			c.capture("kill @e[type=!player,distance=..64]")
			c.advance(21)
		}
	})
}
