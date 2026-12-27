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
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func sendBedClick(t *testing.T, peer *conformance.PlayClient, x, sequence int32) {
	t.Helper()
	var use protocol.Buffer
	use.VarInt(0)
	use.Position(x, -60, 10)
	use.VarInt(1)
	use.Float(.5)
	use.Float(1)
	use.Float(.5)
	use.Bool(false)
	use.Bool(false)
	use.VarInt(sequence)
	mixedSend(t, peer, server.IDPlayUseItemOnSB, use.Bytes())
}

func sendBedWake(t *testing.T, peer *conformance.PlayClient) {
	t.Helper()
	var wake protocol.Buffer
	wake.VarInt(peer.EntityID)
	wake.VarInt(0)
	wake.VarInt(0)
	mixedSend(t, peer, server.IDPlayPlayerCommandSB, wake.Bytes())
}

// A clock command is not a sky update. Use an exact player position,
// check the interaction acknowledgment and retain only bed feedback.
func sleepBedAttempt(t *testing.T, peer *conformance.PlayClient, sequence int32) []string {
	t.Helper()
	var feedback []string
	sendBedClick(t, peer, 10, sequence)
	mixedWait(t, peer, func(p conformance.Packet) bool {
		if p.ID == server.IDPlaySystemChatCB {
			key := chatKey(p.Data)
			if strings.HasPrefix(key, "sleep.") || strings.HasPrefix(key, "block.minecraft.bed.") {
				if p.Data[len(p.Data)-1] != 1 {
					t.Fatalf("%s missing action bar", key)
				}
				feedback = append(feedback, key)
			}
		}
		if p.ID != server.IDPlayBlockChangedAck {
			return false
		}
		r := protocol.NewPacketReader(p.Data)
		got, err := r.VarInt()
		return err == nil && got == sequence && r.Remaining() == 0
	})

	return feedback
}

func sleepPositionPresent(t *testing.T, d *movingBorderDriver) bool {
	t.Helper()
	return readSleepingPosition(t, d.command("data get entity @s sleeping_pos"))
}

func readSleepingPosition(t *testing.T, packets []conformance.Packet) bool {
	t.Helper()
	for _, p := range packets {
		if p.ID != server.IDPlaySystemChatCB {
			continue
		}
		r := bytes.NewReader(p.Data)
		value, err := nbt.ReadUnnamed(r)
		if err != nil {
			t.Fatal(err)
		}
		if containsCommandTranslation(value, "commands.data.entity.query") {
			return true
		}
		if containsCommandTranslation(value, "arguments.nbtpath.nothing_found") {
			return false
		}
	}
	t.Fatal("missing sleeping_pos result")
	return false
}

func waitForSleepExit(t *testing.T, d *movingBorderDriver, age int64) {
	t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	for sleepPositionPresent(t, d) {
		if time.Now().After(deadline) {
			t.Fatal("remained asleep at frozen age", age)
		}
		time.Sleep(20 * time.Millisecond)
	}
	d.expectAge(age)
}

func expectedBedWeather(mode string, left int32) weatherSaveProbeState {
	switch mode {
	case "clear":
		return weatherSaveProbeState{clear: left, rain: 1, thunder: 1}
	case "rain":
		return weatherSaveProbeState{rain: left, thunder: left, raining: 1}
	case "thunder":
		return weatherSaveProbeState{rain: left, thunder: left, raining: 1, thundering: 1}
	default:
		panic("invalid test weather mode")
	}
}

// Set up an admitted, frozen player over a complete, unoccupied bed.
// The returned age is the baseline for all later step checks.
func prepareFrozenBed(t *testing.T, d *movingBorderDriver) int64 {
	t.Helper()
	awaitSleepColumn(t, d.client, 0, 0)
	command := func(cmd, key string) []any { t.Helper(); return movingBorderReply(t, d.command(cmd), key) }
	rule := func(name, value string) { t.Helper(); command("gamerule "+name+" "+value, "commands.gamerule.set") }
	command("tick freeze", "commands.tick.status.frozen")
	age := d.age()
	command("tick rate 100", "commands.tick.rate.success")
	rule("spawn_mobs", "false")
	rule("random_tick_speed", "0")
	command("setblock 10 -60 10 red_bed[part=foot,facing=south,occupied=false]", "commands.setblock.success")
	command("setblock 10 -60 11 red_bed[part=head,facing=south,occupied=false]", "commands.setblock.success")
	return age
}

// Freeze world time across the actual wake. Player frames still run.
// Random delay draws must first appear on the following world step.
func TestSleepWeatherCycleParity(t *testing.T) {
	withEffectiveSpawnServers(t, func(t *testing.T, addr, world string, save func() error) {
		ctx, cancel := context.WithTimeout(t.Context(), 6*time.Minute)
		defer cancel()
		peer := compactSaveOpen(t, ctx, addr, 776, effectiveDriverName)
		defer peer.Close()
		d := movingBorderDriver{t: t, ctx: ctx, client: peer}
		command := func(cmd, key string) []any { t.Helper(); return movingBorderReply(t, d.command(cmd), key) }
		rule := func(name, value string) { t.Helper(); command("gamerule "+name+" "+value, "commands.gamerule.set") }
		age := prepareFrozenBed(t, &d)
		step := func(n int) { t.Helper(); d.step(age, n); age += int64(n) }
		snapshot := func(label string, day int64, asleep bool) weatherSaveProbeState {
			t.Helper()
			if save == nil {
				command("save-all flush", "commands.save.success")
			} else if err := save(); err != nil {
				t.Fatal(err)
			}
			w := recordWeatherSaveProbe(t, label, world)
			p := readPlayerSaveNBT(t, world, effectiveDriverName)
			_, saved := p["sleeping_pos"]
			if live := sleepPositionPresent(t, &d); saved != asleep || live != asleep {
				t.Fatalf("%s sleeping saved=%t live=%t want %t", label, saved, live, asleep)
			}
			// The timer advances independently after waking.
			if asleep && p["SleepTimer"] != int16(100) {
				t.Fatalf("%s held SleepTimer=%v", label, p["SleepTimer"])
			}
			args := command("time query day", "commands.time.query.timeline")
			if got := args[1].(map[string]any)[""]; got != day {
				t.Fatalf("%s daytime=%v want %d", label, got, day)
			}
			d.expectAge(age)
			return w
		}
		check := func(label string, day int64, asleep bool, want weatherSaveProbeState) {
			t.Helper()
			if got := snapshot(label, day, asleep); got != want {
				t.Fatalf("%s got %+v want %+v", label, got, want)
			}
		}
		for i, tc := range []struct {
			name, mode, weather, clock string
			hour, ramp                 int
			change                     string
			ticks                      int
			reset                      bool
		}{
			{"rain", "rain", "true", "true", 18000, 26, "", 0, true},
			{"held", "thunder", "false", "true", 18000, 26, "", 0, false},
			{"day", "thunder", "true", "true", 6000, 102, "", 0, true},
			{"pause", "clear", "true", "false", 18000, 102, "", 0, false},
			{"storm", "thunder", "true", "false", 18000, 102, "", 0, true},
			{"dry", "clear", "true", "true", 18000, 102, "", 0, false},
			{"both", "rain", "false", "false", 18000, 102, "", 0, false},
			{"fading", "thunder", "true", "true", 18000, 102, "clear", 80, true},
			{"rising", "clear", "true", "true", 18000, 102, "rain", 19, false},
			{"cutoff", "clear", "true", "true", 18000, 102, "rain", 20, true},
			{"late", "thunder", "true", "true", 18000, 102, "clear", 81, false},
		} {
			rule("advance_time", tc.clock)
			rule("advance_weather", tc.weather)
			rule("players_sleeping_percentage", "101")
			command("tp @s 10.5 -60 9.5 0 0", "commands.teleport.success.location.single")
			command(fmt.Sprintf("time set %d", tc.hour), "commands.time.set.absolute")
			set := func(mode string) { command("weather "+mode+" 6000t", "commands.weather.set."+mode) }
			set(tc.mode)
			step(tc.ramp)
			day := int64(tc.hour)
			left := int32(6000)
			advance := func(n int) {
				if tc.clock == "true" {
					day += int64(n)
				}
				if tc.weather == "true" {
					left -= int32(n)
				}
			}
			advance(tc.ramp)
			check(tc.name+"-before", day, false, expectedBedWeather(tc.mode, left))
			if got := sleepBedAttempt(t, peer, int32(41+i)); len(got) != 1 || got[0] != "sleep.not_possible" {
				t.Fatalf("%s bed feedback %v", tc.name, got)
			}
			if !sleepPositionPresent(t, &d) {
				t.Fatal(tc.name, "did not enter bed")
			}
			step(104)
			advance(104)
			mode := tc.mode
			if tc.change != "" {
				mode = tc.change
				set(mode)
				left = 6000
				step(tc.ticks)
				advance(tc.ticks)
			}
			expected := expectedBedWeather(mode, left)
			check(tc.name+"-rested", day, true, expected)
			rule("players_sleeping_percentage", "100")
			waitForSleepExit(t, &d, age)
			if tc.clock == "true" {
				day = 0
			}
			if tc.reset {
				expected = weatherSaveProbeState{clear: expected.clear}
			}
			check(tc.name+"-wake", day, false, expected)
			for j := 1; j <= 2; j++ {
				step(1)
				advance(1)
				label := fmt.Sprintf("%s-after-%d", tc.name, j)
				if !tc.reset || mode == "clear" {
					check(label, day, false, expectedBedWeather(mode, left))
				} else if j == 1 {
					expected = snapshot(label, day, false)
					if expected.clear != 0 || expected.raining != 0 || expected.thundering != 0 ||
						expected.rain < 12000 || expected.rain > 180000 || expected.thunder < 12000 || expected.thunder > 180000 {
						t.Fatalf("%s dry draw %+v", label, expected)
					}
				} else {
					expected.rain--
					expected.thunder--
					check(label, day, false, expected)
				}
			}
		}
	})
}

func TestBedSkyLevelParity(t *testing.T) {
	withEffectiveSpawnServers(t, func(t *testing.T, addr, world string, save func() error) {
		ctx, cancel := context.WithTimeout(t.Context(), 6*time.Minute)
		defer cancel()
		peer := compactSaveOpen(t, ctx, addr, 776, effectiveDriverName)
		defer peer.Close()
		d := movingBorderDriver{t: t, ctx: ctx, client: peer}
		command := func(cmd, key string) []any { t.Helper(); return movingBorderReply(t, d.command(cmd), key) }
		rule := func(name, value string) { t.Helper(); command("gamerule "+name+" "+value, "commands.gamerule.set") }
		age := prepareFrozenBed(t, &d)
		step := func(n int) { t.Helper(); d.step(age, n); age += int64(n) }
		rule("advance_time", "false")
		rule("advance_weather", "false")
		rule("players_sleeping_percentage", "101")
		sequence := int32(80)
		attempt := func(label string, hour, n int, allowed bool) {
			t.Helper()
			sequence++
			command("tp @s 10.5 -60 9.5 0 0", "commands.teleport.success.location.single")
			command(fmt.Sprintf("time set %d", hour), "commands.time.set.absolute")
			step(n)
			args := command("time query day", "commands.time.query.timeline")
			if got := args[1].(map[string]any)[""]; got != int64(hour) {
				t.Fatalf("%s day=%v want %d", label, got, hour)
			}
			feedback := sleepBedAttempt(t, peer, sequence)
			want := "block.minecraft.bed.no_sleep"
			if allowed {
				want = "sleep.not_possible"
			}
			active := sleepPositionPresent(t, &d)
			if active != allowed || len(feedback) != 1 || feedback[0] != want {
				t.Fatalf("%s hour=%d age=%d asleep=%t feedback=%v want %t and %s", label, hour, age, active, feedback, allowed, want)
			}
			if active {
				sendBedWake(t, peer)
				waitForSleepExit(t, &d, age)
			}
		}
		for _, window := range []struct {
			mode        string
			first, last int
		}{
			{"clear", 12523, 23477},
			{"rain", 12002, 23998},
			{"thunder", 0, 23999},
		} {
			command("weather "+window.mode+" 6000t", "commands.weather.set."+window.mode)
			step(102)
			for _, hour := range []int{0, 6000, 12001, 12002, 12522, 12523, 18000, 23477, 23478, 23998, 23999} {
				attempt(window.mode, hour, 2, hour >= window.first && hour <= window.last)
			}
		}
		command("weather clear 6000t", "commands.weather.set.clear")
		step(102)
		command("weather thunder 6000t", "commands.weather.set.thunder")
		attempt("rising-78", 6000, 78, false)
		attempt("rising-79", 6000, 1, true)
		attempt("full", 6000, 23, true)
		command("weather clear 6000t", "commands.weather.set.clear")
		attempt("fading-21", 6000, 21, true)
		attempt("fading-22", 6000, 1, false)
	})
}

// Waking in daylight does not require a successful night skip. Check
// both halves and prove the positive controls outlast player updates.
func TestDaylightWakeParity(t *testing.T) {
	withEffectiveSpawnServers(t, func(t *testing.T, addr, world string, save func() error) {
		ctx, cancel := context.WithTimeout(t.Context(), 6*time.Minute)
		defer cancel()
		peer := compactSaveOpen(t, ctx, addr, 776, effectiveDriverName)
		defer peer.Close()
		d := movingBorderDriver{t: t, ctx: ctx, client: peer}
		command := func(cmd, key string) []any { t.Helper(); return movingBorderReply(t, d.command(cmd), key) }
		rule := func(name, value string) { t.Helper(); command("gamerule "+name+" "+value, "commands.gamerule.set") }
		age := prepareFrozenBed(t, &d)
		step := func(n int) { t.Helper(); d.step(age, n); age += int64(n) }
		rule("advance_time", "false")
		rule("advance_weather", "false")
		rule("players_sleeping_percentage", "101")

		command("scoreboard objectives add SleepProbe dummy", "commands.scoreboard.objectives.add.success")
		timer := func() int32 {
			t.Helper()
			command("execute store result score @s SleepProbe run data get entity @s SleepTimer", "commands.data.entity.query")
			return readEndReturnInteger(t, &d, "scoreboard players get @s SleepProbe", "commands.scoreboard.players.get.success")
		}
		sequence := int32(500)
		clock := func(hour int) { t.Helper(); command(fmt.Sprintf("time set %d", hour), "commands.time.set.absolute") }
		check := func(active bool) {
			t.Helper()
			if got := sleepPositionPresent(t, &d); got != active {
				t.Fatalf("sequence %d sleeping=%t, want %t", sequence, got, active)
			}
			for i, part := range []string{"foot", "head"} {
				command(fmt.Sprintf("execute if block 10 -60 %d red_bed[part=%s,occupied=%t]", 10+i, part, active), "commands.execute.conditional.pass")
			}
			d.expectAge(age)
		}
		rested := func() {
			t.Helper()
			deadline := time.Now().Add(5 * time.Second)
			for timer() != 100 {
				if time.Now().After(deadline) {
					t.Fatal("sleep timer did not reach 100")
				}
				time.Sleep(20 * time.Millisecond)
			}
			check(true)
		}
		enter := func(hour int) {
			t.Helper()
			command("tp @s 10.5 -60 9.5 0 0", "commands.teleport.success.location.single")
			clock(hour)
			step(2)
			sequence++
			if got := sleepBedAttempt(t, peer, sequence); len(got) != 1 || got[0] != "sleep.not_possible" {
				t.Fatalf("entry %d got %v", sequence, got)
			}
			check(true)
		}
		exit := func() {
			t.Helper()
			waitForSleepExit(t, &d, age)
			check(false)
		}
		for _, tc := range []struct {
			mode        string
			first, last int
		}{{"clear", 12523, 23477}, {"rain", 12002, 23998}} {
			command("weather "+tc.mode+" 6000t", "commands.weather.set."+tc.mode)
			step(102)
			for _, boundary := range [][2]int{{tc.first, tc.first - 1}, {tc.last, tc.last + 1}} {
				enter(18000)
				clock(boundary[0])
				rested()
				clock(boundary[1])
				exit()
			}
		}
		command("weather clear 6000t", "commands.weather.set.clear")
		step(102)
		enter(23477)
		rule("advance_time", "true")
		step(1)
		exit()
		rule("advance_time", "false")
		command("weather thunder 6000t", "commands.weather.set.thunder")
		step(102)
		enter(6000)
		command("weather clear 6000t", "commands.weather.set.clear")
		step(21)
		rested()
		step(1)
		exit()
	})
}
