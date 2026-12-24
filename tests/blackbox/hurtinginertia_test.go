//go:build blackbox

// Hurting-projectile inertia parity — vanilla
// (AbstractHurtingProjectile.applyInertia javap) scales
// delta+normalize(delta)*accelerationPower by getInertia: 0.95 base,
// 1.0 for the wind-charge pair, 0.73 for a dangerous WitherSkull, and
// getLiquidInertia 0.8 (1.0 for wind charges) while isInWater. The
// bytecode's four BUBBLE addParticle calls are a dedicated-server
// no-op, so only the delta profile reaches the wire.
//
// WitherSkull.dangerous is entity metadata index 8 (BOOLEAN) plus the
// "dangerous" NBT key — read via getBooleanOr and written
// unconditionally by addAdditionalSaveData, so `data get` answers it
// for every skull.
package blackbox

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestHurtingInertiaParity(t *testing.T) {
	// Keep the whole 42-tick flight in view. Separate rows prevent the
	// faster plain skull from colliding with its dangerous counterpart.
	lanes := []struct {
		name   string
		y, z   float64
		danger int8
		speed  float64
	}{
		{"water_dangerous", -59, 4.5, 1, .5}, {"water_plain", -59, 7.5, 0, .5},
		{"air_dangerous", -40, 4.5, 1, .5}, {"air_plain", -40, 7.5, 0, .5},
		{"still_dangerous", -59, 10.5, 1, 0}, {"still_plain", -59, 13.5, 0, 0},
	}
	type track struct {
		id       int32
		metadata string
		motions  []string
		lastX    float64
	}
	runMobAirProbe(t, "Hurt", func(p *mobAirProbe) {
		t := p.t
		movingBorderReply(t, p.command("fill -16 -61 2 28 -57 15 minecraft:water"), "commands.fill.success")
		movingBorderReply(t, p.command("scoreboard objectives add SkullFrame minecraft.custom:minecraft.play_time"), "commands.scoreboard.objectives.add.success")
		movingBorderReply(t, p.command("scoreboard objectives setdisplay sidebar SkullFrame"), "commands.scoreboard.objectives.display.set")
		var frame int32
		tracks := map[string]*track{}
		ids := map[int32]*track{}
		capture := func(pk conformance.Packet) {
			r := protocol.NewPacketReader(pk.Data)
			switch pk.ID {
			case server.IDPlayUpdateScore:
				who, a := r.String()
				obj, b := r.String()
				value, c := r.VarInt()
				if a != nil || b != nil || c != nil {
					t.Fatalf("malformed score %x", pk.Data)
				}
				if who == p.client.Username() && obj == "SkullFrame" {
					if frame != 0 && value != frame+1 {
						t.Fatalf("skipped score %d to %d", frame, value)
					}
					frame = value
				}
			case server.IDPlayRemoveEntity:
				n, err := r.VarInt()
				if err != nil || n < 0 || n > int32(len(pk.Data)) {
					t.Fatal("invalid removal")
				}
				for i := int32(0); i < n; i++ {
					if id, err := r.VarInt(); err != nil || ids[id] != nil {
						t.Fatalf("unexpected removal %d (%v)", id, err)
					}
				}
			case server.IDPlayEntityMetadata, server.IDPlayEntityMotion:
				id, err := r.VarInt()
				if err != nil {
					t.Fatal(err)
				}
				tr := ids[id]
				if tr == nil {
					return
				}
				raw := string(pk.Data[len(pk.Data)-r.Remaining():])
				if pk.ID == server.IDPlayEntityMetadata {
					tr.metadata += raw
					return
				}
				x, y, z, ok := decodeLpVec3(r)
				if !ok || r.Remaining() != 0 || x <= 0 || y != 0 || z != 0 {
					t.Fatalf("unexpected motion for %d: %x", id, pk.Data)
				}
				tr.lastX = x
				tr.motions = append(tr.motions, fmt.Sprintf("%x", raw))
			}
		}
		for _, l := range lanes {
			const x = -14.5
			if err := p.client.Command(fmt.Sprintf("summon minecraft:wither_skull %.1f %g %.1f {Motion:[%.1fd,0d,0d],dangerous:%db}", x, l.y, l.z, l.speed, l.danger)); err != nil {
				t.Fatal(err)
			}
			id := waitEntityAtBB(t, p.client, "wither_skull", x, l.y, l.z)
			if ids[id] != nil {
				t.Fatalf("duplicate skull id %d", id)
			}
			frame = 0 // The spawn receipt can include unrelated scores.
			tr := &track{id: id}
			ids[id], tracks[l.name] = tr, tr
			noteUseFence(t, p.ctx, p.client, "paired-"+l.name, capture)
			if strings.Contains(tr.metadata, "\x08\x08\x01") != (l.danger == 1) {
				t.Fatalf("%s pairing metadata %x", l.name, tr.metadata)
			}
		}
		p.stepWatching(42, capture)
		// Include the next gate after stopping, whatever the original
		// phase. Frozen player frames advance tracking but not flight.
		end := frame + 12
		waitNoteUsePacket(t, p.ctx, p.client, "settled skulls", func(q conformance.Packet) bool {
			capture(q)
			return frame >= end
		})
		for _, l := range lanes {
			tr := tracks[l.name]
			s := p.query(tr.id, capture)
			if got := s["dangerous"]; got != l.danger {
				t.Fatalf("%s dangerous = %#v, want %d", l.name, got, l.danger)
			}
			t.Logf("%s %v pos %v", l.name, tr.motions, s["Pos"])
			if (len(tr.motions) == 0) != (l.speed == 0) {
				t.Errorf("%s motion count %d", l.name, len(tr.motions))
			}
			checkSkullFlight(t, l.name, l.speed, l.danger == 1, l.y == -59, tr.motions, entityVectorBB(t, s, "Pos")[0], entityVectorBB(t, s, "Motion")[0])
		}
		// Water overrides the danger penalty. Plain air converges toward
		// 1.9, both water lanes toward .4 and dangerous air toward .27.
		wd, wp := tracks["water_dangerous"], tracks["water_plain"]
		if !(tracks["air_dangerous"].lastX < wd.lastX && wp.lastX < tracks["air_plain"].lastX) {
			t.Error("unexpected air/water inertia ordering")
		}
	})
}

// The first sample identifies the phase of the ten-frame tracker.
// It is independent for each skull because the summons cross player
// frames. Check every quantized sample, including the final frozen
// refresh, and independently check the double-precision trajectory.
func checkSkullFlight(t *testing.T, name string, speed float64, danger, water bool, got []string, pos, vx float64) {
	t.Helper()
	var v [43]float64
	v[0] = speed
	x := -14.5
	drag := float32(.95)
	if danger {
		drag = .73
	}
	for i := 1; i <= 42; i++ {
		if water && i > 1 {
			drag = .8
		} // initial water contact is established on tick one
		if speed != 0 {
			v[i] = (v[i-1] + .1) * float64(drag)
		}
		x += v[i]
	}
	if math.Abs(x-pos) > 1e-12 || math.Abs(v[42]-vx) > 1e-14 {
		t.Errorf("%s x/vx %.17g %.17g want %.17g %.17g", name, pos, vx, x, v[42])
	}
	// Derive the whole sequence from a single starting gate. At rest
	// there is no drift, so even the first gate stays silent.
	for first := 1; first <= 10; first++ {
		last := speed
		var want []string
		for i := first; ; i = min(42, i+10) {
			delta := v[i] - last
			if delta*delta > 1e-7 {
				last = v[i]
				scale := math.Ceil(last)
				axis := uint64(math.Round(16383 * (1 + last/scale)))
				word := uint64(scale) | axis<<3 | 16383<<18 | 16383<<33
				want = append(want, fmt.Sprintf("%02x%02x%08x", byte(word), byte(word>>8), uint32(word>>16)))
			}
			if i == 42 {
				break
			}
		}
		if slices.Equal(got, want) {
			return
		}
	}
	t.Errorf("%s motion %v does not follow any ten-frame phase", name, got)
}
