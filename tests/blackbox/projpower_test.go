//go:build blackbox

package blackbox

import (
	"fmt"
	"math"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// All six accelerating projectile types plus a bare-motion control.
// Motion payloads below are the observed 26.2 bytes excluding entity ID.
// The zero-power breeze charge never changes velocity in these five
// steps. The zero-power fireball still slows down and reports zero.
func TestProjectilePowerParity(t *testing.T) {
	runMobAirProbe(t, "PowerProbe", func(p *mobAirProbe) {
		t := p.t
		const wind = 4
		const breeze = 5
		const bare = 6
		lanes := []struct {
			kind, tag                 string
			y, power, finalVX, finalX float64
			motion                    [5]string
		}{
			{"fireball", "0d", -54, 0, .1547561777903291, -5.640367593755558, [5]string{"41617ffefffe", "615c7ffefffe", "c1577ffefffe", "61537ffefffe", "314f7ffefffe"}},
			{"small_fireball", "-0.0125d", -50, -.0125, .10102915240005145, -5.8070540695074895, [5]string{"295b7ffefffe", "89507ffefffe", "69467ffefffe", "d13c7ffefffe", "b1337ffefffe"}},
			{"dragon_fireball", "0.025f", -46, float64(float32(.025)), .2622102301720745, -5.30699463728405, [5]string{"696d7ffefffe", "19747ffefffe", "717a7ffefffe", "79807ffefffe", "39867ffefffe"}},
			{"wither_skull", "", -42, .1, .5845723809125504, -4.306875787740103, [5]string{"e1917ffefffe", "39bb7ffefffe", "81e27ffefffe", "d1077ffeffff", "412b7ffeffff"}},
			{"wind_charge", "0.005d", -38, .005, .27, -5.5600000000000005, [5]string{"f1687ffefffe", "29737ffefffe", "d1237ffefffe", "01577ffefffe", "318a7ffefffe"}},
			{"breeze_wind_charge", "0d", -34, 0, .2, -5.499999999999999, [5]string{}},
			{"snowball", "0.02d", -20, 0, 0, 0, [5]string{"59657ffef862", "51647ffef0de", "51637ffee96a", "51627ffee20a", "59617ffedaba"}},
		}
		byID := map[int32]int{}
		for i, lane := range lanes {
			extra := "Motion:[0.2d,0d,0d]"
			if lane.tag != "" {
				extra += ",acceleration_power:" + lane.tag
			}
			p.spawn(lane.kind, lane.kind, -6.5, lane.y, extra)
			id := p.ids[lane.kind]
			if _, used := byID[id]; used {
				t.Fatalf("repeated entity ID %d", id)
			}
			byID[id] = i
		}
		movingBorderReply(t, p.command("scoreboard objectives add PowerAge minecraft.custom:minecraft.play_time"), "commands.scoreboard.objectives.add.success")
		movingBorderReply(t, p.command("scoreboard objectives setdisplay sidebar PowerAge"), "commands.scoreboard.objectives.display.set")
		ids := server.LatestVersion().IDs
		var frame, expectPower int32
		var previousDelimiter, expectClose bool
		got := map[int]string{}
		capture := func(q conformance.Packet) {
			if expectClose && q.ID != ids.PlayBundleDelimiter {
				t.Fatalf("power followed by %#x", q.ID)
			}
			if expectPower != 0 && q.ID != ids.PlayProjectilePower {
				t.Fatalf("motion of %d followed by %#x", expectPower, q.ID)
			}
			wasDelimiter := previousDelimiter
			previousDelimiter = q.ID == ids.PlayBundleDelimiter
			r := protocol.NewPacketReader(q.Data)
			switch q.ID {
			case server.IDPlayUpdateScore:
				who, a := r.String()
				obj, b := r.String()
				n, c := r.VarInt()
				if a != nil || b != nil || c != nil {
					t.Fatalf("invalid score %x", q.Data)
				}
				if who == p.client.Username() && obj == "PowerAge" {
					if frame != 0 && n != frame+1 {
						t.Fatalf("skipped player score %d to %d", frame, n)
					}
					frame = n
				}
			case ids.PlayBundleDelimiter:
				if len(q.Data) > 0 {
					t.Fatalf("bundle delimiter %x", q.Data)
				}
				expectClose = false
			case ids.PlaySetEntityMotion:
				id, err := r.VarInt()
				if err != nil {
					t.Fatal(err)
				}
				i, tracked := byID[id]
				if !tracked {
					return
				}
				if _, repeated := got[i]; repeated {
					t.Fatalf("duplicate motion of %s", lanes[i].kind)
				}
				got[i] = fmt.Sprintf("%x", q.Data[len(q.Data)-r.Remaining():])
				if i != bare {
					if !wasDelimiter {
						t.Fatalf("unbundled motion of %s", lanes[i].kind)
					}
					expectPower = id
				}
			case ids.PlayProjectilePower:
				id, a := r.VarInt()
				power, b := r.Double()
				i, tracked := byID[id]
				if a != nil || b != nil || !tracked || i == bare || id != expectPower || r.Remaining() != 0 || math.Float64bits(power) != math.Float64bits(lanes[i].power) {
					t.Fatalf("power %x for %d, pending %d, want %v", q.Data, id, expectPower, lanes[i].power)
				}
				expectPower = 0
				expectClose = true
			}
		}
		check := func(label string, step int, resetLane int) {
			t.Helper()
			// Hold world age fixed through more than a full tracker cycle.
			if frame == 0 {
				waitNoteUsePacket(t, p.ctx, p.client, "power score", func(q conformance.Packet) bool { capture(q); return frame > 0 })
			}
			end := frame + 23
			waitNoteUsePacket(t, p.ctx, p.client, "power refresh", func(q conformance.Packet) bool { capture(q); return frame >= end })
			for i, lane := range lanes {
				tag := p.query(p.ids[lane.kind], capture)
				power := tag["acceleration_power"]
				if i == bare && power != nil || i != bare && power != lane.power {
					t.Errorf("%s %s power %#v want %g", label, lane.kind, power, lane.power)
				}
				if i != bare && step == 5 {
					vx := entityVectorBB(t, tag, "Motion")[0]
					x := entityVectorBB(t, tag, "Pos")[0]
					if math.Abs(vx-lane.finalVX) > 1e-14 || math.Abs(x-lane.finalX) > 1e-14 {
						t.Errorf("%s final x/vx %.17g %.17g want %.17g %.17g", lane.kind, x, vx, lane.finalX, lane.finalVX)
					}
				}
			}
			noteUseFence(t, p.ctx, p.client, "complete-"+label, capture)
			if expectPower != 0 || expectClose {
				t.Fatalf("unfinished power bundle at %s", label)
			}
			for i, lane := range lanes {
				want := ""
				if step > 0 {
					want = lane.motion[step-1]
				} else if i == resetLane {
					want = "91197ffefffe"
				}
				if body, exists := got[i]; body != want || exists != (want != "") {
					t.Errorf("%s %s got motion %q want %q", label, lane.kind, body, want)
				}
			}
			clear(got)
		}
		check("initial", 0, -1)
		for step := 1; step <= 5; step++ {
			if step >= 2 && step <= 4 {
				cmd := "data merge entity @e[type=wind_charge,limit=1] "
				resetLane := -1
				switch step {
				case 2:
					lanes[wind].power = .02
					cmd += "{acceleration_power:0.02d}"
				case 3:
					resetLane = wind
					cmd += "{Motion:[0.05d,0d,0d]}"
				case 4:
					lanes[wind].power = .1
					cmd = "data remove entity @e[type=wind_charge,limit=1] acceleration_power"
				}
				label := fmt.Sprintf("change-%d", step)
				notePowerCommand(t, p.ctx, p.client, cmd, "commands.data.entity.modified", label, capture)
				check(label, 0, resetLane)
			}
			p.stepWatching(1, capture)
			check(fmt.Sprintf("flight-%d", step), step, -1)
		}
		// A different numeric tag type must not shadow the live Double
		// in subsequent queries. A power-only change is still silent.
		lanes[wind].power = float64(float32(.025))
		notePowerCommand(t, p.ctx, p.client, "data merge entity @e[type=wind_charge,limit=1] {acceleration_power:0.025f}", "commands.data.entity.modified", "float", capture)
		check("float", 0, -1)
		// The previously steady breeze charge also emits a bundle on
		// a changed velocity, with its own explicit zero power.
		notePowerCommand(t, p.ctx, p.client, "data merge entity @e[type=breeze_wind_charge,limit=1] {Motion:[0.05d,0d,0d]}", "commands.data.entity.modified", "breeze", capture)
		check("breeze", 0, breeze)
	})
}
