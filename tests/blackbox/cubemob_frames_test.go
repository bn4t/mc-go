package blackbox

import (
	"fmt"
	"math"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// cubeTrace starts with the spawn position and consumes every subsequent
// position packet, including those interleaved with command receipts. A high
// velocity packet is not a hop: a single ascending arc can emit several.
type cubeTrace struct {
	name, selector string
	id             int32
	pos            [3]float64
	airborne       bool
	takeoffs       int
	arcs           []float64
	arcDistance    float64
	moves          int
	highVelocity   int
	maxVy          float64
}

type cubeProbe struct {
	t      *testing.T
	c      net.Conn
	pw     *protocol.Writer
	sink   *chatSink
	serial int
	bodies []*cubeTrace
}

func newCubeProbe(t *testing.T, name, addr string) *cubeProbe {
	t.Helper()
	c, pr, pw := joinPlayBlackbox(t, addr, "CubeProbe")
	awaitPlayReadyBlackbox(t, name, c, pr, pw)
	return &cubeProbe{t: t, c: c, pw: pw, sink: newChatSinkResolvedTP(pr, pw)}
}

func (p *cubeProbe) fold(lines []string) []string {
	p.t.Helper()
	ids := server.LatestVersion().IDs
	for _, line := range lines {
		prefix, raw, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		packetID, err := strconv.ParseInt(prefix, 0, 32)
		if err != nil {
			continue
		}
		r := protocol.NewPacketReader([]byte(raw))
		if int32(packetID) == server.IDPlaySpawnEntity {
			eid, e1 := r.VarInt()
			_, e2 := r.UUID()
			typ, e3 := r.VarInt()
			x, e4 := r.Double()
			y, e5 := r.Double()
			z, e6 := r.Double()
			if e1 != nil || e2 != nil || e3 != nil || e4 != nil || e5 != nil || e6 != nil {
				p.t.Fatal("short cube spawn")
			}
			for _, b := range p.bodies {
				if b.id == 0 && typ == mustEType(p.t, b.name) {
					b.id, b.pos = eid, [3]float64{x, y, z}
					p.t.Logf("spawn %s id=%d pos=%v", b.name, b.id, b.pos)
					break
				}
			}
			continue
		}
		if int32(packetID) != ids.PlayMoveEntityPos && int32(packetID) != ids.PlayMoveEntityPosRot && int32(packetID) != ids.PlayEntityTeleportCB && int32(packetID) != server.IDPlayEntityMotion {
			continue
		}
		eid, err := r.VarInt()
		if err != nil {
			p.t.Fatal("short cube packet id")
		}
		var b *cubeTrace
		for _, candidate := range p.bodies {
			if candidate.id != 0 && candidate.id == eid {
				b = candidate
				break
			}
		}
		if b == nil {
			continue
		}
		if int32(packetID) == server.IDPlayEntityMotion {
			_, vy, _, err := r.ReadLpVec3()
			if err != nil || math.IsNaN(vy) || math.IsInf(vy, 0) {
				p.t.Fatal("invalid cube velocity")
			}
			if vy > 0.3 {
				b.highVelocity++
				b.maxVy = math.Max(b.maxVy, vy)
			}
			continue
		}
		next := b.pos
		if int32(packetID) == ids.PlayEntityTeleportCB {
			x, e1 := r.Double()
			y, e2 := r.Double()
			z, e3 := r.Double()
			if e1 != nil || e2 != nil || e3 != nil {
				p.t.Fatal("short cube absolute position")
			}
			next = [3]float64{x, y, z}
		} else {
			x, e1 := r.Short()
			y, e2 := r.Short()
			z, e3 := r.Short()
			if e1 != nil || e2 != nil || e3 != nil {
				p.t.Fatal("short cube relative position")
			}
			next[0] += float64(x) / 4096
			next[1] += float64(y) / 4096
			next[2] += float64(z) / 4096
		}
		for _, n := range next {
			if math.IsNaN(n) || math.IsInf(n, 0) {
				p.t.Fatal("nonfinite cube position")
			}
		}
		distance := math.Hypot(next[0]-b.pos[0], next[2]-b.pos[2])
		air := next[1] > -60+0.002
		if !b.airborne && air {
			b.airborne = true
			b.takeoffs++
			b.arcDistance = 0
		}
		if b.airborne {
			b.arcDistance += distance
			if !air {
				b.arcs = append(b.arcs, b.arcDistance)
				b.airborne = false
			}
		}
		b.pos = next
		b.moves++
	}
	return lines
}

func (p *cubeProbe) command(cmd string) []string {
	p.t.Helper()
	p.serial++
	marker := fmt.Sprintf("CubeReceipt%d", p.serial)
	sendCommand(p.t, p.pw, cmd)
	sendCommand(p.t, p.pw, "say "+marker)
	return p.fold(waitForExactSayBB(p.t, p.sink, marker, 30*time.Second))
}

func (p *cubeProbe) clock() int64 {
	p.t.Helper()
	for _, line := range p.command("time query gametime") {
		key, args, ok := componentArgs(line)
		if ok && key == "commands.time.query.gametime" && len(args) > 0 {
			if n, ok := args[0].(int64); ok {
				return n
			}
		}
	}
	p.t.Fatal("missing cube game-time receipt")
	return 0
}

func (p *cubeProbe) step(n int) {
	p.t.Helper()
	start := p.clock()
	p.command(fmt.Sprintf("tick step %d", n))
	deadline := time.Now().Add(20 * time.Second)
	for {
		now := p.clock()
		if now > start+int64(n) {
			p.t.Fatalf("cube step overran: %d -> %d, requested %d", start, now, n)
		}
		if now == start+int64(n) {
			break
		}
		if time.Now().After(deadline) {
			p.t.Fatalf("cube step incomplete: %d -> %d, requested %d", start, now, n)
		}
		time.Sleep(10 * time.Millisecond)
	}
	// Game time can advance before the final entity/tracker tick completes.
	time.Sleep(100 * time.Millisecond)
	if now := p.clock(); now != start+int64(n) {
		p.t.Fatalf("cube step did not settle: %d -> %d", start, now)
	}
}

// A pairing packet alone does not establish an entity-ticking column.
// Observe a world step on both columns before the cubes even exist.
// This preserves the first-step assertion and the opposite ID phases.
func (p *cubeProbe) prepareArena() {
	p.t.Helper()
	p.command("gamemode spectator @s")
	p.command("tp @s 8.5 -60 25")
	p.reply("gamerule minecraft:spawn_mobs false", "commands.gamerule.set")
	p.command("tick rate 40")
	p.command("tick freeze")
	var clocks [2]string
	for i, x := range []float64{8.5, 28.5} {
		tag := fmt.Sprintf("CubeClock%d", i)
		clocks[i] = "@e[type=item,tag=" + tag + ",limit=1]"
		p.reply(fmt.Sprintf(`summon item %.1f -50 8.5 {Tags:["%s"],NoGravity:1b,Item:{id:"minecraft:stone",count:1}}`, x, tag), "commands.summon.success")
	}
	ages := func() (a [2]int) {
		for i, selector := range clocks {
			n, ok := p.data(selector, "Age").(float64)
			if !ok || n < 0 || n != math.Trunc(n) {
				p.t.Fatalf("bad %s age %v", selector, n)
			}
			a[i] = int(n)
		}
		return
	}
	last := ages()
	for range 20 {
		p.step(1)
		next := ages()
		p.t.Logf("cube column ages %v to %v", last, next)
		if next == [2]int{last[0] + 1, last[1] + 1} {
			return
		}
		for i, n := range next {
			if n < last[i] || n > last[i]+1 {
				p.t.Fatalf("clock %d age %d to %d", i, last[i], n)
			}
		}
		last = next
	}
	p.t.Fatalf("cube columns did not tick together, ages %v", last)
}

func (p *cubeProbe) reply(command, key string) []any {
	p.t.Helper()
	for _, line := range p.command(command) {
		if k, args, ok := componentArgs(line); ok && k == key {
			return args
		}
	}
	p.t.Fatalf("no %s for %q", key, command)
	return nil
}

func (p *cubeProbe) data(selector, path string) any {
	p.t.Helper()
	args := p.reply("data get entity "+selector+" "+path, "commands.data.entity.query")
	if len(args) != 2 {
		p.t.Fatalf("bad %s %s arguments %v", selector, path, args)
	}
	r := snbtReader{s: mobKBComponentTextBB(args[1])}
	v := r.value()
	if r.truncated || v == nil {
		p.t.Fatalf("bad %s %s data %v", selector, path, args[1])
	}
	return v
}

func (p *cubeProbe) position(b *cubeTrace) (pos [3]float64) {
	p.t.Helper()
	values, valid := p.data(b.selector, "Pos").([]any)
	if !valid || len(values) != 3 {
		p.t.Fatalf("bad %s position %v", b.name, values)
	}
	for i := range pos {
		pos[i], valid = hrNum(values[i])
		if !valid || math.IsNaN(pos[i]) || math.IsInf(pos[i], 0) {
			p.t.Fatal("invalid physical cube position")
		}
	}
	return
}

// A per-frame physical acceleration check does not compare random headings.
// The dry targetless keep-jumping goal runs on full selector frames, while
// the MoveControl WAIT frame retains velocity but supplies no air input.
func TestCubeHopDrivePhaseParity(t *testing.T) {
	targets := requireBlackboxFiles(t, map[string]string{"command-spam-threshold-seconds": "0"}, map[string]string{"ops.json": opsJSONFor("CubeProbe")}, nil)
	defer targets.cleanup()
	for _, leg := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		p := newCubeProbe(t, leg.name, leg.addr)
		p.prepareArena()
		p.bodies = []*cubeTrace{
			{name: "slime", selector: "@e[type=slime,tag=CubeProbeS,limit=1]"},
			{name: "magma_cube", selector: "@e[type=magma_cube,tag=CubeProbeM,limit=1]"},
		}
		p.command("summon slime 8.5 -60 8.5 {Size:1,Tags:[\"CubeProbeS\"]}")
		p.command("summon magma_cube 28.5 -60 8.5 {Size:1,Tags:[\"CubeProbeM\"]}")
		var positions [2][3]float64
		var deltas [2][2]float64
		var airborneFrames [2]int
		var drives, coasts [2]int
		for i, b := range p.bodies {
			if b.id == 0 {
				t.Fatalf("%s: missing %s spawn", leg.name, b.name)
			}
			positions[i] = p.position(b)
		}
		if p.bodies[0].id%2 == p.bodies[1].id%2 {
			t.Fatalf("%s: expected opposite entity ID phases, got %d and %d", leg.name, p.bodies[0].id, p.bodies[1].id)
		}
		start := p.clock()
		for tick := 1; tick <= 40; tick++ {
			p.step(1)
			for i, b := range p.bodies {
				next := p.position(b)
				wireError := math.Hypot(next[0]-b.pos[0], next[2]-b.pos[2])
				if wireError > 0.005 || math.Abs(next[1]-b.pos[1]) > 0.005 {
					t.Errorf("%s %s tick=%d tracked position %v differs from physical %v", leg.name, b.name, tick, b.pos, next)
				}
				dx, dz := next[0]-positions[i][0], next[2]-positions[i][2]
				if tick == 1 {
					first := math.Hypot(dx, dz)
					if first < 0.0075 || first > 0.0085 {
						t.Errorf("%s %s id=%d first-frame horizontal displacement %.9f, want ~0.008", leg.name, b.name, b.id, first)
					}
				}
				if positions[i][1] > -60+0.002 && next[1] > -60+0.002 {
					airborneFrames[i]++
					if airborneFrames[i] >= 2 {
						wantDrive := (int32(tick)+b.id)%2 == 0
						// Native can zero a very small velocity component before
						// travel. Retain both possible baselines below that
						// threshold; this test pins drive versus WAIT, not the
						// separate small-velocity normalization behavior.
						xBase := []float64{0.91 * deltas[i][0]}
						zBase := []float64{0.91 * deltas[i][1]}
						if math.Abs(xBase[0]) < 0.0030001 {
							xBase = append(xBase, 0)
						}
						if math.Abs(zBase[0]) < 0.0030001 {
							zBase = append(zBase, 0)
						}
						input, best := 0.0, math.Inf(1)
						for _, x := range xBase {
							for _, z := range zBase {
								candidate := math.Hypot(dx-x, dz-z)
								difference := candidate
								if wantDrive {
									difference = math.Abs(candidate - 0.008)
								}
								if difference < best {
									input, best = candidate, difference
								}
							}
						}
						t.Logf("%s %s id=%d tick=%d physical=%v wire=%v input=%.9f drive=%v", leg.name, b.name, b.id, tick, next, b.pos, input, wantDrive)
						if wantDrive {
							drives[i]++
							if input < 0.007 || input > 0.0085 {
								t.Errorf("%s %s tick=%d drive input %.9f", leg.name, b.name, tick, input)
							}
						} else {
							coasts[i]++
							if input > 0.00001 {
								t.Errorf("%s %s tick=%d coast input %.9f", leg.name, b.name, tick, input)
							}
						}
					}
				} else {
					airborneFrames[i] = 0
				}
				positions[i], deltas[i] = next, [2]float64{dx, dz}
			}
		}
		if got := p.clock(); got != start+40 {
			t.Fatalf("%s: 40 steps changed clock %d -> %d", leg.name, start, got)
		}
		for i, b := range p.bodies {
			if drives[i] < 2 || coasts[i] < 2 || b.takeoffs < 1 || len(b.arcs) < 1 || b.moves < 2 {
				t.Errorf("%s %s: insufficient witnesses drives=%d coasts=%d takeoffs=%d arcs=%v moves=%d", leg.name, b.name, drives[i], coasts[i], b.takeoffs, b.arcs, b.moves)
			}
			t.Logf("%s %s id=%d 40 ticks drives=%d coasts=%d takeoffs=%d arcs=%v high-vy-packets=%d", leg.name, b.name, b.id, drives[i], coasts[i], b.takeoffs, b.arcs, b.highVelocity)
		}
		p.c.Close()
	}
}
