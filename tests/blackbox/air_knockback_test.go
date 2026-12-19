//go:build blackbox

package blackbox

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func joinCombatPlayer(t *testing.T, addr, name, pos string) (*protocol.Writer, *chatSink, int32) {
	t.Helper()
	c, r, w, eid := joinPlayEid(t, addr, name)
	t.Cleanup(func() { c.Close() })
	sx, sy, sz := waitTeleportBlackbox(t, c, r, w, 1)
	if err := sendMovePosRot(w, sx, sy, sz); err != nil {
		t.Fatal(err)
	}
	if err := w.WritePacket(server.IDPlayPlayerLoadedSB, nil); err != nil {
		t.Fatal(err)
	}
	sendCommand(t, w, "gamemode adventure @s")
	sendCommand(t, w, "tp @s "+pos+" 0 0")
	x, y, z := waitTeleportBlackbox(t, c, r, w, 2)
	if err := sendMovePosRot(w, x, y, z); err != nil {
		t.Fatal(err)
	}
	return w, newChatSinkTP(r, w), eid
}

func TestPlayerAirHitParity(t *testing.T) {
	tg := requireBlackboxFiles(t, map[string]string{"view-distance": "2", "allow-flight": "true"}, map[string]string{"ops.json": opsJSONFor("Walker", "Watcher")}, nil)
	defer tg.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			w, sink, _ := joinCombatPlayer(t, target.addr, "Walker", "2.5 -60 0.5")
			v, peer, id := joinCombatPlayer(t, target.addr, "Watcher", "2.5 -60 2.5")
			setupPlayerTickBarrierBB(t, w)
			sendCommand(t, w, "gamerule minecraft:natural_health_regeneration false")
			collect := func(m string) []string { return waitForExactSayBB(t, sink, m, 6*time.Second) }
			waitPlayerTicksBB(t, w, collect, "init", 65)
			// After takeoff the player stays at the reported position. Gravity
			// eventually moves the server-side box into the floor each tick.
			// A later downward packet and a landing keep the same velocity.
			const push = "f9ffb3315c59"
			for index, step := range []struct {
				name            string
				y               float64
				ground          bool
				tracked, direct string
			}{
				{"jump", -59.96, false, "f9ff7ffeebed", push},
				{"fall", -59.98, false, "", push},
				{"floor", -60, false, "", push},
				{"land", -60, true, "", push},
				// Below the 0.003 dead zone, vertical speed resets before
				// each gravity step. The box never reaches the floor.
				{"air", -59, false, "f9ff7ffeff7d", "f9ffb330ff7d"},
				{"sprint", -59, false, "f9ff9998ff79", "f9ffbffeff79"},
			} {
				switch step.name {
				case "air":
					sendCommand(t, v, "attribute @s gravity base set 0.002")
					sendCommand(t, v, "attribute @s jump_strength base set 0.002")
				case "sprint":
					sendTrackedPose(t, v, 2.5, -60, 2.5, 0, 0, true)
					waitPlayerTicksBB(t, w, collect, "landing", 4)
					// Zero drag keeps the sprint impulse stable across the network round trip.
					sendCommand(t, v, "attribute @s air_drag_modifier base set 0")
					sendPlayerCommand(v, 1, 0)
				}
				sendTrackedPose(t, v, 2.5, step.y, 2.5, 0, 0, step.ground)
				lines, other := captureCombatAction(t, w, sink, peer, step.name, 24, func() {
					var b protocol.Buffer
					b.VarInt(id)
					if err := w.WritePacket(server.IDPlayAttackSB, b.Bytes()); err != nil {
						t.Fatal(err)
					}
				})
				if hp := nbtFloatOf(t, sink, w, "Watcher", "Health"); hp != float64(19-index) {
					t.Errorf("%s health %g want %d", step.name, hp, 19-index)
				}
				checkHitMotionBB(t, step.name, "attacker", lines, id, step.tracked)
				checkHitMotionBB(t, step.name, "victim", other, id, step.direct)
				if step.name == "sprint" {
					checkSprintDragBB(t, w, collect)
				}
			}
		})
	}
}

func checkHitMotionBB(t *testing.T, stage, viewer string, stream []string, id int32, velocity string) {
	t.Helper()
	var got []string
	for _, line := range stream {
		data, ok := strings.CutPrefix(line, "0x65:")
		if !ok {
			continue
		}
		entity, n, err := protocol.ReadVarIntFromBytes([]byte(data))
		if err != nil {
			t.Fatal(err)
		}
		if entity == id {
			got = append(got, fmt.Sprintf("%x", data[n:]))
		}
	}
	var want []string
	if velocity != "" {
		want = []string{velocity}
	}
	if !slices.Equal(got, want) {
		t.Errorf("%s %s motion %v want %v", stage, viewer, got, want)
	}
}

func checkSprintDragBB(t *testing.T, w *protocol.Writer, collect func(string) []string) {
	t.Helper()
	read := func() [3]float64 {
		sendCommand(t, w, "data get entity Watcher Motion")
		sendCommand(t, w, "say MOTION")
		for _, line := range collect("MOTION") {
			if key, args, ok := componentArgs(line); ok && key == "commands.data.entity.query" && len(args) == 2 {
				return parseMotionBB(t, mobKBComponentTextBB(args[1]))
			}
		}
		t.Fatal("no Motion reply")
		return [3]float64{}
	}
	if got := read(); got != [3]float64{0, -.002, .2} {
		t.Errorf("after sprint hit Motion=%v", got)
	}
	sendCommand(t, w, "attribute Watcher air_drag_modifier base set 1")
	waitPlayerTicksBB(t, w, collect, "decay", 4)
	got := read()
	// Command processing can span multiple ticks. The sample must
	// be an exact member of the decay sequence before it reaches zero.
	z := .2
	for range 45 {
		z *= float64(float32(.91))
		if z == got[2] {
			break
		}
	}
	if got != [3]float64{0, -.002 * float64(float32(.98)), z} || z < .003 {
		t.Errorf("after restoring drag Motion=%v", got)
	}
	waitPlayerTicksBB(t, w, collect, "stop", 48)
	if got := read(); got != [3]float64{0, -.002 * float64(float32(.98)), 0} {
		t.Errorf("after stopping Motion=%v", got)
	}
}

func sendTrackedPose(t *testing.T, w *protocol.Writer, x, y, z float64, yaw, pitch float32, ground bool) {
	t.Helper()
	var b protocol.Buffer
	b.Double(x)
	b.Double(y)
	b.Double(z)
	b.Float(yaw)
	b.Float(pitch)
	b.Bool(ground)
	if err := w.WritePacket(server.IDPlayMovePosRotSB, b.Bytes()); err != nil {
		t.Fatal(err)
	}
}

func captureCombatAction(t *testing.T, w *protocol.Writer, sink, peer *chatSink, stage string, chargeTicks int, act func()) ([]string, []string) {
	t.Helper()
	collect := func(marker string) []string { return waitForExactSayBB(t, sink, marker, 6*time.Second) }
	waitPlayerTicksBB(t, w, collect, stage, chargeTicks)
	sendCommand(t, w, "say BEFORE")
	collect("BEFORE")
	waitForExactSayBB(t, peer, "BEFORE", 6*time.Second)
	act()
	var lines []string
	waitPlayerTicksBB(t, w, func(marker string) []string {
		packets := collect(marker)
		lines = append(lines, packets...)
		return packets
	}, stage, 6)
	sendCommand(t, w, "say AFTER")
	return append(lines, collect("AFTER")...), waitForExactSayBB(t, peer, "AFTER", 6*time.Second)
}
