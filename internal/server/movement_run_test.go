package server

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math/rand/v2"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"mc-go/internal/protocol"
)

// A run must send every player exactly what handling each packet alone sends.
func TestMovementRunMatchesSingleSteps(t *testing.T) {
	for _, tc := range []struct {
		name    string
		players int
		spacing int
		locator bool
		frames  int
	}{
		{"locator", 90, 16, true, 60},
		{"crowded", 70, 5, true, 60},
		{"distant", 64, 48, true, 60},
		{"pairs only", 60, 16, false, 40},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for seed := uint64(1); seed <= 2; seed++ {
				testMovementRunStream(t, tc.players, tc.spacing, tc.locator, tc.frames, seed)
			}
		})
	}
}

type runPacket struct {
	id      int32
	data    []byte
	subject string
}

type runCrowd struct {
	s       *Server
	players []*Session
	objects map[string]bool
}

func newRunCrowd(t *testing.T, players, spacing int, locator bool) *runCrowd {
	t.Helper()
	s := New("unused")
	s.dims[dimOverworld].skylight = false
	s.MaxPlayers, s.ViewDistance, s.SimulationDistance = players, 4, 4
	s.gameRules["minecraft:locator_bar"] = fmt.Sprint(locator)
	t.Cleanup(func() {
		for _, d := range s.dims {
			d.w.Stop()
		}
	})
	c := &runCrowd{s: s, players: make([]*Session, players), objects: map[string]bool{}}
	width := 10
	admitTestCrowd(t, s, c.players, func(i int) (float64, float64) {
		return 8.5 + float64(i%width*spacing), 8.5 + float64(i/width*spacing)
	})
	s.simulationAction(func() {
		for i, kind := range []string{"pig", "item", "armor_stand"} {
			typ, _ := EntityTypeID(kind)
			e := &Entity{Type: typ, UUID: [16]byte{1, byte(i)}, Dim: dimOverworld, X: 40 + float64(i*30), Y: -60, Z: 24.5, Living: kind != "item"}
			if kind == "item" {
				e.Item = ItemStack{ID: ItemStone, Count: 1}
			}
			e.NoAI = true
			c.objects[fmt.Sprintf("entity %d", s.entities.Spawn(e).ID)] = true
		}
		c.deliverColumns()
	})
	return c
}

// deliverColumns keeps the arena delivered, so that no result depends on
// background column loading.
func (c *runCrowd) deliverColumns() {
	for _, q := range c.players {
		q.sentMu.Lock()
		for x := -8; x < 40; x++ {
			for z := -8; z < 40; z++ {
				k := [2]int{x, z}
				q.queued[k] = true
				q.setDeliveredLocked(k, true)
			}
		}
		q.sentMu.Unlock()
	}
}

// settle waits for the windows of players that entered another chunk.
func (c *runCrowd) settle() {
	for busy := true; busy; {
		busy = false
		c.s.simulationAction(func() {
			for _, q := range c.players {
				busy = busy || q.livePreparation != nil
			}
		})
		if busy {
			runtime.Gosched()
		}
	}
}

// drain returns whole messages: a bundle, or one packet outside a bundle.
func (c *runCrowd) drain() [][]runPacket {
	out := make([][]runPacket, len(c.players))
	for i, q := range c.players {
		var bundle []byte
		open, subject := false, ""
		for len(q.sendCh) > 0 {
			p := <-q.sendCh
			id, data := p.id, bytes.Clone(p.data)
			q.retireOutbound(p)
			switch {
			case id == q.ids().PlayBundleDelimiter:
				if open {
					out[i] = append(out[i], runPacket{id, bundle, subject})
				}
				open, bundle, subject = !open, nil, ""
			case open:
				if subject == "" {
					subject = packetSubject(q, id, data)
				}
				bundle = fmt.Appendf(bundle, "%#x:%x ", id, data)
			default:
				out[i] = append(out[i], runPacket{id, data, packetSubject(q, id, data)})
			}
		}
	}
	return out
}

func packetSubject(q *Session, id int32, data []byte) string {
	if id == IDPlayForgetChunk {
		return fmt.Sprintf("column %x", data)
	}
	if id == q.ids().PlayWaypoint {
		return fmt.Sprintf("marker %x", data[2:18])
	}
	b := data
	if id == q.ids().PlayRemoveEntity {
		b = b[1:]
	}
	v, _ := binary.Uvarint(b)
	return fmt.Sprintf("entity %d", v)
}

// comparable orders what the single path takes from a map. Player pairings and
// indexed markers keep their exact place.
func comparable(p []runPacket, objects map[string]bool, exact bool) []runPacket {
	var fixed, loose []runPacket
	for _, u := range p {
		if exact && !objects[u.subject] && u.id != IDPlayForgetChunk {
			fixed = append(fixed, u)
		} else {
			loose = append(loose, u)
		}
	}
	// Departures that come together leave a map in any order, too.
	remove := LatestVersion().IDs.PlayRemoveEntity
	for a := 0; a < len(fixed); a++ {
		b := a
		for b < len(fixed) && fixed[b].id == remove {
			b++
		}
		slices.SortFunc(fixed[a:b], func(x, y runPacket) int { return bytes.Compare(x.data, y.data) })
		a = max(a, b-1)
	}
	slices.SortStableFunc(loose, func(a, b runPacket) int { return strings.Compare(a.subject, b.subject) })
	return append(fixed, loose...)
}

func testMovementRunStream(t *testing.T, players, spacing int, locator bool, frames int, seed uint64) {
	t.Helper()
	single, batched := newRunCrowd(t, players, spacing, locator), newRunCrowd(t, players, spacing, locator)
	random := rand.New(rand.NewPCG(seed, 26))
	type pose struct{ x, y, z float64 }
	poses := make([]pose, players)
	for i, q := range single.players {
		poses[i].x, poses[i].y, poses[i].z, _, _, _ = q.Pos()
	}
	ids := LatestVersion().IDs
	longest, total, marked, blocks, anchors := 0, 0, 0, 0, 0
	for frame := range frames {
		var group []struct {
			who int
			p   protocol.Packet
		}
		send := func(who int, id int32, data []byte) {
			group = append(group, struct {
				who int
				p   protocol.Packet
			}{who, protocol.Packet{ID: id, Data: data}})
		}
		for _, i := range random.Perm(players) {
			rounds := 1
			if random.IntN(12) == 0 {
				rounds = 2
			}
			for range rounds {
				var b protocol.Buffer
				p := &poses[i]
				move := func(dx, dy, dz float64, ground byte) {
					p.x, p.y, p.z = p.x+dx, p.y+dy, p.z+dz
					b.Double(p.x)
					b.Double(p.y)
					b.Double(p.z)
					b.Byte(ground)
					send(i, ids.PlayMovePosSB, b.Bytes())
				}
				step := func(limit float64) float64 { return (random.Float64()*2 - 1) * limit }
				switch random.IntN(40) {
				case 0: // turn in place
					b.Float(float32(random.IntN(360)))
					b.Float(float32(random.IntN(90)))
					b.Byte(1)
					send(i, ids.PlayMoveRotSB, b.Bytes())
				case 1: // may cross a chunk
					move(step(6), 0, step(6), 1)
				case 2, 3: // leave the ground and land
					move(step(.3), .42, step(.3), 0)
					b.Reset()
					move(step(.3), -.42, step(.3), 1)
				case 4: // another player's view of this one changes too
					b.VarInt(0)
					send(i, IDPlaySwingArmSB, b.Bytes())
				case 5: // stands still
				default:
					move(step(.7), 0, step(.7), 1)
				}
			}
			send(i, IDPlayClientTickEndSB, nil)
		}
		run := func(c *runCrowd, batch bool) [][]runPacket {
			c.s.simulationAction(func() {
				c.s.moveRun.open = batch
				var queued []queuedPacket
				for _, g := range group {
					q := c.players[g.who]
					h := (*Server).handleMove
					switch g.p.ID {
					case IDPlayClientTickEndSB:
						h = (*Server).handleClientTickEnd
					case IDPlaySwingArmSB:
						h = (*Server).handleSwing
					}
					p := protocol.Packet{ID: g.p.ID, Data: bytes.Clone(g.p.Data)}
					queued = append(queued, queuedPacket{session: q, packet: p, handle: h, epoch: q.inputEpoch.Load()})
				}
				for len(queued) > 0 {
					n := min(len(queued), 64)
					c.s.handleQueuedPacketsOwned(queued[:n], time.Time{})
					queued = queued[n:]
					steps := c.s.moveRun.steps
					longest = max(longest, len(steps))
					for i := range steps {
						if steps[i].slot >= 0 {
							marked++
						}
						if steps[i].block {
							blocks++
						}
						if steps[i].rebase {
							anchors++
						}
					}
				}
				c.s.completeMovementRunOwned()
				c.s.moveRun.open = false
			})
			c.settle()
			return c.drain()
		}
		compare := func(when string, exact bool, a, b [][]runPacket) {
			t.Helper()
			for i := range a {
				a[i], b[i] = comparable(a[i], single.objects, exact), comparable(b[i], single.objects, exact)
				total += len(a[i])
				for k := range max(len(a[i]), len(b[i])) {
					if k >= len(a[i]) || k >= len(b[i]) || a[i][k].id != b[i][k].id || !bytes.Equal(a[i][k].data, b[i][k].data) {
						show := func(p []runPacket) string {
							var s string
							for n := max(0, k-1); n < min(len(p), k+3); n++ {
								s += fmt.Sprintf(" %#x:%x", p[n].id, p[n].data)
							}
							return s
						}
						t.Fatalf("seed %d frame %d %s, player %d packet %d of %d/%d\nsingle %s\nrun    %s",
							seed, frame, when, i, k, len(a[i]), len(b[i]), show(a[i]), show(b[i]))
					}
				}
			}
		}
		indexed := !locator || single.s.wpMotion != nil && !single.s.wpMotion.recheck
		compare("packets", indexed, run(single, false), run(batched, true))
		if locator && (single.s.wpMotion == nil) != (batched.s.wpMotion == nil) {
			t.Fatalf("seed %d frame %d: locator index present %t, with runs %t", seed, frame, single.s.wpMotion != nil, batched.s.wpMotion != nil)
		}
		tick := func(c *runCrowd) [][]runPacket {
			c.s.simulationAction(func() {
				c.s.holdOutboundOwned()
				c.s.entityTrackStep()
				c.s.waypointTickStep()
				c.s.releaseOutboundOwned()
				c.deliverColumns()
			})
			return c.drain()
		}
		compare("tick", false, tick(single), tick(batched))
	}
	if longest < 8 || total < players*frames {
		t.Fatalf("longest run %d and %d packets do not exercise runs", longest, total)
	}
	if locator && (marked < 100 || blocks < 20) {
		t.Fatalf("only %d locator steps, %d into another block", marked, blocks)
	}
	t.Logf("seed %d: longest run %d, %d messages, open at a group's end: %d locator steps, %d into another block, %d past the anchor",
		seed, longest, total, marked, blocks, anchors)
}
