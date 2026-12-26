package blackbox

import (
	"context"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// Wait for the actual arming transition. Target acquisition can take
// different numbers of steps. The fuse and the escape window start
// at arming, regardless of time spent getting into range.
func TestCreeperSwellParity(t *testing.T) {
	targets := requireBlackboxFiles(t, map[string]string{"view-distance": "3", "simulation-distance": "3", "gamemode": "creative", "command-spam-threshold-seconds": "0"},
		map[string]string{"ops.json": opsJSONFor("P")}, func(s *server.Server) {
			s.ViewDistance, s.SimulationDistance = 3, 3
			s.GameMode = server.GameModeCreative
		})
	defer targets.cleanup()
	for _, leg := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(leg.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
			defer cancel()
			peer := compactSaveOpen(t, ctx, leg.addr, 776, "P")
			defer peer.Close()
			d := &combatClock{t: t, peer: peer}
			d.freezeAt(3, 2.5, -60, 8.5, map[[2]int32]bool{{0, 0}: true, {1, 0}: true})
			d.waitForEntityTicks([2]int32{0, 0})
			d.command("gamemode survival P", "commands.gamemode.success.self")
			d.command("gamerule minecraft:natural_health_regeneration false", "commands.gamerule.set")
			d.advance(4)
			const target = "@e[tag=Swell,limit=1]"
			var eid int32
			var directions []int32
			var blasts [][3]float64
			const explode = 0x24
			d.extra = []int32{explode}
			d.observe = func(p conformance.Packet) {
				r := protocol.NewPacketReader(p.Data)
				switch p.ID {
				case server.IDPlaySpawnEntity:
					n, a := r.VarInt()
					_, b := r.UUID()
					kind, c := r.VarInt()
					if a != nil || b != nil || c != nil || n <= 0 {
						t.Fatalf("bad add %x", p.Data)
					}
					if kind == mustEType(t, "creeper") {
						if eid != 0 {
							t.Fatalf("unexpected second creeper %d", n)
						}
						eid = n
					}
				case server.IDPlayEntityMetadata:
					n, err := r.VarInt()
					if err != nil {
						t.Fatal(err)
					}
					if n != eid || eid == 0 {
						return
					}
					rest, _ := r.Read(r.Remaining())
					if entry, ok := decodeMetaEntries(t, rest)[16]; ok {
						rr := protocol.NewPacketReader(entry.val)
						dir, err := rr.VarInt()
						if err != nil || entry.typ != 1 || rr.Remaining() != 0 || (dir != 1 && dir != -1) {
							t.Fatalf("bad swell direction %x", rest)
						}
						directions = append(directions, dir)
					}
				case explode:
					x, a := r.Double()
					y, b := r.Double()
					z, c := r.Double()
					power, e := r.Float()
					if a != nil || b != nil || c != nil || e != nil || power != 3 {
						t.Fatalf("bad blast %x", p.Data)
					}
					blasts = append(blasts, [3]float64{x, y, z})
				}
			}
			value := func(query string) string {
				t.Helper()
				args := d.command("data get entity "+query, "commands.data.entity.query")
				if len(args) != 2 {
					t.Fatalf("%s reply %v", query, args)
				}
				return mobKBComponentTextBB(args[1])
			}
			number := func(s string) float64 {
				t.Helper()
				n, err := strconv.ParseFloat(strings.TrimRight(s, "df"), 64)
				if err != nil || math.IsNaN(n) || math.IsInf(n, 0) {
					t.Fatalf("invalid value %q", s)
				}
				return n
			}
			position := func(sel string) [3]float64 {
				t.Helper()
				fields := posNum.FindAllString(value(sel+" Pos"), -1)
				if len(fields) != 3 {
					t.Fatalf("%s position %v", sel, fields)
				}
				return [3]float64{number(fields[0]), number(fields[1]), number(fields[2])}
			}
			arm := func(x, z float64) {
				t.Helper()
				eid, directions = 0, nil
				d.command(fmt.Sprintf("summon creeper %.1f -60 %.1f {Tags:[Swell]}", x, z), "commands.summon.success")
				if p := position(target); p != [3]float64{x, -60, z} {
					t.Fatalf("summon position %v", p)
				}
				begin := d.age
				for d.age-begin < 180 && len(directions) == 0 {
					d.advance(3)
				}
				if eid == 0 || !slices.Equal(directions, []int32{1}) {
					t.Fatalf("creeper %d did not arm: %v", eid, directions)
				}
				t.Logf("creeper %d armed by step %d", eid, d.age-begin)
			}

			// Follow a six-block approach, the stopped position mid-fuse
			// and the blast itself with the original distance and health bands.
			if p := position("P"); p != [3]float64{2.5, -60, 8.5} {
				t.Fatalf("start %v", p)
			}
			arm(8.5, 8.5)
			d.advance(12)
			mid := position(target)
			d.advance(12)
			late := position(target)
			if len(blasts) != 0 {
				t.Fatal("premature blast")
			}
			d.advance(8)
			d.command("execute if entity "+target, "commands.execute.conditional.fail")
			if len(blasts) != 1 || !slices.Equal(directions, []int32{1}) {
				t.Fatalf("blasts %v directions %v", blasts, directions)
			}
			for _, p := range [][3]float64{mid, late, blasts[0]} {
				r := math.Hypot(p[0]-2.5, p[2]-8.5)
				if p[1] != -60 || r < 2 || r > 3.4 || math.Hypot(p[0]-mid[0], p[2]-mid[2]) > .01 {
					t.Fatalf("mid %v late %v blast %v distance %f", mid, late, blasts, r)
				}
			}
			hp := number(value("P Health"))
			if hp <= 0 || hp >= 4 {
				t.Fatalf("post-blast health %g outside (0,4)", hp)
			}
			t.Logf("blast at %v health %f", blasts[0], hp)

			// Use an intact part of the floor. Leave an armed creeper
			// mid-fuse, then advance beyond the full duration of its fuse.
			d.command("effect give P minecraft:instant_health 1 200", "commands.effect.give.success.single")
			d.command("tp P 2.5 -60 2.5 0 0", "commands.teleport.success.location.single")
			d.advance(14)
			if p := position("P"); p != [3]float64{2.5, -60, 2.5} || number(value("P Health")) != 20 {
				t.Fatalf("bad escape start %v", p)
			}
			arm(5, 2.5)
			d.advance(15)
			if !slices.Equal(directions, []int32{1}) {
				t.Fatalf("lost target before escape %v", directions)
			}
			d.command("tp P 20.5 -60 2.5 0 0", "commands.teleport.success.location.single")
			d.advance(42)
			if p := position("P"); p != [3]float64{20.5, -60, 2.5} {
				t.Fatalf("escape position %v", p)
			}
			end := position(target)
			hp = number(value("P Health"))
			if !slices.Equal(directions, []int32{1, -1}) || len(blasts) != 1 || hp != 20 {
				t.Fatalf("escape directions %v blasts %v hp %g", directions, blasts, hp)
			}
			t.Logf("escaped with health %g, creeper at %v", hp, end)
		})
	}
}
