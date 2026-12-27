//go:build blackbox

package blackbox

import (
	"bytes"
	"fmt"
	"math"
	"slices"

	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestDispenserLaunchParity(t *testing.T) {
	withWindCoverServers(t, func(t *testing.T, d *respawnBlockDriver) {
		d.require("tp @s 4.5 132 4.5", "commands.teleport.success.location.single")
		// The common stand has a bedrock floor. Clear the downward exit.
		d.require("setblock 8 131 8 air", "commands.setblock.success")
		c := &combatClock{t: t, peer: d.client, age: d.frozenAge, extra: []int32{server.IDPlayEntityMotion, 0x87, 0x24}}
		c.advance(10)

		directions := [...]struct {
			name string
			v    [3]float64
		}{
			{"down", [3]float64{0, -1, 0}}, {"up", [3]float64{0, 1, 0}}, {"north", [3]float64{0, 0, -1}},
			{"south", [3]float64{0, 0, 1}}, {"west", [3]float64{-1, 0, 0}}, {"east", [3]float64{1, 0, 0}},
		}

		for _, cfg := range []struct {
			item, kind, meta string
			event            int
		}{
			{"arrow", "arrow", "", 1002},
			{"spectral_arrow", "spectral_arrow", "", 1002},
			{"tipped_arrow", "arrow", "", 1002},
			{"snowball", "snowball", "08070194080000ff", 1002},
			{"egg", "egg", "080701a4080000ff", 1002},
			{"blue_egg", "egg", "080701a5080000ff", 1002},
			{"brown_egg", "egg", "080701a6080000ff", 1002},
			{"experience_bottle", "experience_bottle", "080701df090000ff", 1002},
			{"splash_potion", "splash_potion", "080701a90a0000ff", 1002},
			{"lingering_potion", "lingering_potion", "080701ac0a0000ff", 1002},
			{"fire_charge", "small_fireball", "080701e0090000ff", 1018},
			{"firework_rocket", "firework_rocket", "080701f80900000a0801ff", 1004},
		} {
			const shot = "@e[type=!player,distance=..18,sort=nearest,limit=1]"
			for face, dir := range directions {
				label := cfg.item + " " + dir.name
				d.command("setblock 8 132 8 air")
				d.require("setblock 8 132 8 dispenser[facing="+dir.name+"]", "commands.setblock.success")
				count := 3
				cost := "if items block 8 132 8 container.0 minecraft:" + cfg.item + "[count=2]"
				if cfg.kind == "splash_potion" || cfg.kind == "lingering_potion" {
					count = 1
					cost = "unless items block 8 132 8 container.0 *"
				}
				d.command(fmt.Sprintf("item replace block 8 132 8 container.0 with minecraft:%s %d", cfg.item, count))
				if !d.matches(fmt.Sprintf("if items block 8 132 8 container.0 minecraft:%s[count=%d]", cfg.item, count)) {
					t.Fatal(label, "input stack")
				}
				pow := "8 131 8"
				if dir.name == "down" {
					pow = "8 133 8"
				}
				var sp dfSpawn
				var events []string
				var tail []byte
				var motion [][]byte
				c.observe = func(q conformance.Packet) {
					r := protocol.NewPacketReader(q.Data)
					switch q.ID {
					case server.IDPlaySpawnEntity:
						got, ok := dfDecodeSpawn(q.Data)
						if !ok || sp.eid != 0 || got.typ != mustEType(t, cfg.kind) || got.eid <= 0 || got.data != 0 || got.headYaw != 0 {
							t.Fatal(label, "spawn", got)
						}
						sp = got
						_, _ = r.VarInt()
						_, _ = r.UUID()
						_, _ = r.VarInt()
						_, _ = r.Read(24)
						tail, _ = r.Read(r.Remaining())
						events = append(events, "spawn")
					case server.IDPlayEntityMotion, 0x87, server.IDPlayEntityMetadata:
						n, _ := r.VarInt()
						if sp.eid > 0 && sp.eid == n {
							b, _ := r.Read(r.Remaining())
							if q.ID == server.IDPlayEntityMotion {
								motion = append(motion, b)
							} else {
								events = append(events, fmt.Sprintf("%x-%x", q.ID, b))
							}
						}
					case server.IDPlayLevelEvent:
						events = append(events, fmt.Sprintf("%x", q.Data))
					case server.IDPlayRemoveEntity:
						events = append(events, "remove")
					}
				}
				c.command("setblock "+pow+" redstone_block", "commands.setblock.success")
				c.advance(4)
				c.now()
				if sp.eid == 0 || sp.uuid == [16]byte{} || d.entityField(shot, "UUID") != uuidIntArray(sp.uuid) {
					t.Fatal(label, "pairing", sp, events)
				}
				pos := parseMotionBB(t, d.entityField(shot, "Pos"))
				v := parseMotionBB(t, d.entityField(shot, "Motion"))
				if !d.matches(cost) || !d.matches("unless data entity "+shot+" Owner") {
					t.Fatal(label, "cost or owner")
				}
				if cfg.kind == "arrow" || cfg.kind == "spectral_arrow" {
					if got := d.entityField(shot, "item"); got != "{count:1,id:\"minecraft:"+cfg.item+"\"}" || d.entityField(shot, "pickup") != "1b" {
						t.Fatal(label, "pickup", got)
					}
				}
				if cfg.kind == "firework_rocket" {
					if d.entityField(shot, "ShotAtAngle") != "1b" || d.entityField(shot, "Life") != "1" || d.entityField(shot, "FireworksItem") != "{count:1,id:\"minecraft:firework_rocket\"}" {
						t.Fatal(label, "rocket state")
					}
				}
				c.now()
				c.observe = nil
				checkNozzleBB(t, label, cfg.kind, dir.v, sp, tail, pos, v)
				want := []string{"spawn"}
				if cfg.meta != "" {
					want = append(want, "63-"+cfg.meta)
				}
				want = append(want, fmt.Sprintf("%08x00000200000080840000000000", cfg.event), fmt.Sprintf("000007d00000020000008084%08x00", face))
				if cfg.meta != "" {
					want = append(want, "63-"+cfg.meta)
				}
				if !slices.Equal(events, want) {
					t.Fatal(label, "events", events, "want", want)
				}
				// A tracker interval can pass while the world clock is frozen.
				for _, p := range motion {
					if !bytes.Equal(p, lpVec3(v[0], v[1], v[2])) {
						t.Fatalf("%s motion %x for %v", label, p, v)
					}
				}
				d.require("kill "+shot, "commands.kill.success.single")
				d.require("setblock "+pow+" air", "commands.setblock.success")
				d.command("item replace block 8 132 8 container.0 with air")
				c.advance(2)
			}
		}
	})
}

// Use the first simulated velocity to recover the motion at the nozzle.
// Random spread is independent for the two servers. A shot must still
// agree with its own spawn packet on every packed component.
func checkNozzleBB(t *testing.T, label string, kind string, axis [3]float64, sp dfSpawn, tail []byte, pos, v [3]float64) {
	t.Helper()
	shaft := kind == "arrow" || kind == "spectral_arrow"
	initial := v
	power, spread := float64(float32(1.1)), .0172275*6
	at := [3]float64{8.5, 132.5, 8.5}
	offset, lift := .7, .1
	switch kind {
	case "small_fireball":
		offset, lift, power, spread = 1, 0, 1, .11485
		// Acceleration along the shot direction precedes drag.
		length := math.Sqrt(v[0]*v[0] + v[1]*v[1] + v[2]*v[2])
		for j := range initial {
			initial[j] *= 1/float64(float32(.95)) - .1/length
		}
	case "firework_rocket":
		offset, lift, power, spread = .5+float64(float32(.00001)), 0, .5, .0172275
	default:
		gravity := .03
		switch kind {
		case "experience_bottle", "splash_potion", "lingering_potion":
			gravity, power, spread = .05, 1.375, .0172275*3
			if kind == "experience_bottle" {
				gravity = .07
			}
		case "arrow", "spectral_arrow":
			// Shafts travel before drag and gravity. Throwables do the reverse.
			initial[1] += .05
			gravity = 0
		}
		for j := range initial {
			initial[j] /= float64(float32(.99))
		}
		initial[1] += gravity
	}
	for j, step := range axis {
		off := step * offset
		if j == 1 {
			off += lift
		}
		at[j] += off
		if !(math.Abs(initial[j]/power-step) <= spread+1e-12) {
			t.Fatal(label, "launch", initial, "outside spread", spread)
		}
		travel := v[j]
		if shaft {
			travel = initial[j]
		}
		if !(math.Abs(pos[j]-(at[j]+travel)) <= 1e-12) {
			t.Fatal(label, "first step", at, pos, v)
		}
	}
	if [3]float64{sp.x, sp.y, sp.z} != at {
		t.Fatal(label, "nozzle", sp, at)
	}
	want := append(lpVec3(initial[0], initial[1], initial[2]), sp.pitch, sp.yaw, 0, 0)
	if !bytes.Equal(tail, want) {
		t.Fatalf("%s launch %v packet %x want %x", label, initial, tail, want)
	}
	for j, a := range []float64{math.Atan2(initial[0], initial[2]), math.Atan2(initial[1], math.Hypot(initial[0], initial[2]))} {
		got := []byte{sp.yaw, sp.pitch}[j]
		degrees := a * 180 / math.Pi
		if got != byte(int(math.Floor((degrees-.001)*256/360))) && got != byte(int(math.Floor((degrees+.001)*256/360))) {
			t.Fatal(label, "angle", j, got, "for", degrees)
		}
	}
}
