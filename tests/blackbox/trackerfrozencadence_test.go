package blackbox

import (
	"bytes"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// While /tick freeze holds the world still, the tracker and the owner
// score continue. Read both from one stream so batching and machine load
// cannot move an update into a neighboring frame.
func TestStationaryFrozenTrackerCadenceParity(t *testing.T) {
	targets := requireBlackboxFiles(t, map[string]string{"view-distance": "2", "command-spam-threshold-seconds": "0"},
		map[string]string{"ops.json": opsJSONFor(stationaryPlayer)}, nil)
	defer targets.cleanup()

	for _, host := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			c, pr, pw, _ := joinPlayEid(t, host.addr, stationaryPlayer)
			defer c.Close()
			awaitPlayReadyBlackbox(t, host.addr, c, pr, pw)
			sink := newFtCadenceSink(pr, pw)
			seq := 0
			command := func(s string) []string {
				seq++
				tag := fmt.Sprintf("FT_RECEIPT%dX", seq)
				sendCommand(t, pw, s)
				sendCommand(t, pw, "say "+tag)
				return ftWaitSay(t, sink, tag)
			}
			gameTime := func() int64 {
				for _, line := range command("time query gametime") {
					if key, args, ok := componentArgs(line); ok && key == "commands.time.query.gametime" && len(args) == 1 {
						if value, ok := args[0].(int64); ok {
							return value
						}
					}
				}
				t.Fatal("missing gametime receipt")
				return 0
			}
			command("tick freeze")
			start := gameTime()
			command("tp @s 0.5 162 -4.5")
			command("tick rate 160")
			command("scoreboard objectives add " + stationaryTime + " minecraft.custom:minecraft.play_time")
			lines := command("scoreboard objectives setdisplay sidebar " + stationaryTime)
			// Seed the initial total before summoning. The score can
			// already exceed one by the time the sidebar becomes visible.
			prefix := fmt.Sprintf("%#x:", server.IDPlayUpdateScore)
			first := int32(-1)
			limit := time.Now().Add(15 * time.Second)
			for first < 0 {
				for _, line := range lines {
					body, ok := strings.CutPrefix(line, prefix)
					if !ok {
						continue
					}
					r := protocol.NewPacketReader([]byte(body))
					holder, a := r.String()
					obj, b := r.String()
					value, d := r.VarInt()
					if a != nil || b != nil || d != nil {
						t.Fatalf("bad score %q", line)
					}
					if holder == stationaryPlayer && obj == stationaryTime {
						first = value
						break
					}
				}
				if first < 0 {
					if time.Now().After(limit) {
						t.Fatalf("missing play_time score: %s", sink.health())
					}
					time.Sleep(10 * time.Millisecond)
					lines = append(lines, sink.take()...)
				}
			}
			lines = append(lines, command("summon camel 2.5 162 0.5 {NoAI:1b,NoGravity:1b,Invulnerable:1b,Silent:1b,PersistenceRequired:1b,Age:10000,Tags:[FTCamel]}")...)
			lines = append(lines, command("summon item -2.5 162 0.5 {Tags:[FTItem],NoGravity:1b,Motion:[0d,0d,0d],Item:{id:\"minecraft:stone\",count:1b}}")...)
			camel, item := stationaryPlayerFrames{}, stationaryPlayerFrames{}
			camelType, itemType := mustEType(t, "camel"), mustEType(t, "item")
			deadline := time.Now().Add(15 * time.Second)
			for {
				for _, ev := range sink.snapshot() {
					if ev.kind != "spawn" {
						continue
					}
					r := protocol.NewPacketReader(ev.raw)
					id, a := r.VarInt()
					_, b := r.UUID()
					typ, d := r.VarInt()
					if a != nil || b != nil || d != nil {
						t.Fatalf("bad spawn %x", ev.raw)
					}
					switch typ {
					case camelType:
						camel.id = id
					case itemType:
						item.id = id
					}
				}
				if camel.id != 0 && item.id != 0 {
					break
				}
				if time.Now().After(deadline) {
					t.Fatalf("missing spawns: %s", sink.health())
				}
				time.Sleep(10 * time.Millisecond)
			}
			camel.frame, item.frame = first-1, first-1
			read := func(lines []string) { camel.read(t, lines); item.read(t, lines) }
			read(lines)
			deadline = time.Now().Add(220 * time.Second)
			for len(camel.body) < 2 || len(item.body) < 2 || camel.frame < max(camel.body[1].previous, item.body[1].previous)+8170 {
				if time.Now().After(deadline) {
					t.Fatalf("score %d, camel %d packets, item %d packets: %s", camel.frame, len(camel.body), len(item.body), sink.health())
				}
				time.Sleep(20 * time.Millisecond)
				read(sink.take())
			}
			if end := gameTime(); end != start {
				t.Fatalf("world time advanced %d to %d", start, end)
			}
			checkFrozenGrid(t, "camel", camel, 2.5, 1200, 1203)
			checkFrozenGrid(t, "item", item, -2.5, 8000, 8020)
		})
	}
}

// The first absolute replaces the ordinary update at gate 400.
// After a reset, 401 further gates are required. An absolute that
// falls between multiples of 60 leaves that periodic grid intact.
func checkFrozenGrid(t *testing.T, name string, observed stationaryPlayerFrames, x float64, firstAbsolute, spacing int32) {
	t.Helper()
	ids := server.LatestVersion().IDs
	spawn, pair := observed.body[0], observed.body[1]
	if spawn.packet != ids.PlaySpawnEntity || spawn.previous != pair.previous {
		t.Fatalf("%s spawn %#x at %d, pairing at %d", name, spawn.packet, spawn.previous, pair.previous)
	}
	var rel, abs protocol.Buffer
	rel.VarInt(observed.id)
	rel.Short(0)
	rel.Short(0)
	rel.Short(0)
	rel.Bool(false)
	abs.VarInt(observed.id)
	abs.Double(x)
	abs.Double(162)
	abs.Double(.5)
	abs.Double(0)
	abs.Double(0)
	abs.Double(0)
	abs.Float(0)
	abs.Float(0)
	abs.Bool(false)
	i := 1
	for age := int32(0); age < observed.frame-pair.previous; age++ {
		packet, body := ids.PlayMoveEntityPos, rel.Bytes()
		if age >= firstAbsolute && (age-firstAbsolute)%spacing == 0 {
			packet, body = ids.PlayEntityTeleportCB, abs.Bytes()
		} else if age%60 != 0 {
			continue
		}
		if i >= len(observed.body) {
			t.Fatalf("%s missing %#x at age %d", name, packet, age)
		}
		ev := observed.body[i]
		if ev.packet != packet || ev.previous != pair.previous+age || !bytes.Equal(ev.raw, body) {
			t.Fatalf("%s update %d: %#x %x at age %d, want %#x %x at %d", name, i, ev.packet, ev.raw, ev.previous-pair.previous, packet, body, age)
		}
		i++
	}
	if i != len(observed.body) {
		t.Fatalf("%s: unexpected updates %+v", name, observed.body[i:])
	}
	t.Logf("%s %d exact position updates through age %d", name, i-1, observed.frame-pair.previous-1)
}

// ftWaitSay blocks until the exact /say marker arrives, like
// waitForExactSayBB but on the cadence sink's chat log.
func ftWaitSay(t *testing.T, sink *ftCadenceSink, marker string) []string {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	var lines []string
	for time.Now().Before(deadline) {
		lines = append(lines, sink.take()...)
		if structureSaidBB(lines, marker) {
			return lines
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("exact /say marker %q never arrived; sink %s", marker, sink.health())
	return lines
}

// ftMedian returns the median of a float slice, or 0 when empty.
func ftMedian(v []float64) float64 {
	if len(v) == 0 {
		return 0
	}
	s := append([]float64(nil), v...)
	sort.Float64s(s)
	if len(s)%2 == 1 {
		return s[len(s)/2]
	}
	return (s[len(s)/2-1] + s[len(s)/2]) / 2
}

// ftFramePeriod derives one frame's wall duration from the periodic gaps:
// consecutive events sit 60 frames apart, so the median gap over sixty
// normalizes each leg's own tick rate without trusting absolute wall time.
func ftFramePeriod(events []ftEvent) time.Duration {
	var gaps []float64
	for i := 1; i < len(events); i++ {
		gaps = append(gaps, float64(events[i].at.Sub(events[i-1].at))/60)
	}
	if len(gaps) == 0 {
		return 50 * time.Millisecond
	}
	sort.Float64s(gaps)
	return time.Duration(gaps[len(gaps)/2])
}

// ftZeroDelta decodes a move_entity_pos body (id + three shorts + flags)
// and reports whether the delta is exactly zero.
func ftZeroDelta(raw []byte) bool {
	r := protocol.NewPacketReader(raw)
	if _, err := r.VarInt(); err != nil {
		return false
	}
	for i := 0; i < 3; i++ {
		d, err := r.Short()
		if err != nil || d != 0 {
			return false
		}
	}
	return true
}

// ftAbsolutePos decodes an entity_position_sync body (id + three doubles +
// rotation + flags) far enough to read the absolute position.
func ftAbsolutePos(raw []byte) (float64, float64, float64, bool) {
	r := protocol.NewPacketReader(raw)
	if _, err := r.VarInt(); err != nil {
		return 0, 0, 0, false
	}
	x, a := r.Double()
	y, b := r.Double()
	z, c := r.Double()
	if a != nil || b != nil || c != nil {
		return 0, 0, 0, false
	}
	return x, y, z, true
}

// ftEvent is one spawn or pos-family packet with the wall time it arrived.
// Arrival time stands in for send time: both legs loop back over the same
// host, and per-packet jitter (a few ms) is far below the 50ms frame the
// phase assertions resolve.
type ftEvent struct {
	at   time.Time
	id   int32
	kind string
	raw  []byte
}

// ftCadenceSink keeps the session alive (keepalive, chunk-batch, SyncPos
// confirm — with no movement echo, so the observer stays where the teleport
// put it) while timestamping every spawn and pos-family packet.
type ftCadenceSink struct {
	mu        sync.Mutex
	ids       map[int32]int
	chat      []string
	total     int
	err       error
	events    []ftEvent
	spawnSeen map[int32]time.Time
}

func newFtCadenceSink(pr *protocol.Reader, pw *protocol.Writer) *ftCadenceSink {
	s := &ftCadenceSink{ids: map[int32]int{}, spawnSeen: map[int32]time.Time{}}
	posIDs := server.LatestVersion().IDs
	go func() {
		for {
			p, err := pr.ReadPacket()
			if err != nil {
				s.mu.Lock()
				s.err = err
				s.mu.Unlock()
				return
			}
			s.mu.Lock()
			s.total++
			s.ids[p.ID]++
			if len(p.Data) < 4096 {
				s.chat = append(s.chat, fmt.Sprintf("%#x:%s", p.ID, string(p.Data)))
			}
			switch p.ID {
			case server.IDPlaySpawnEntity:
				r := protocol.NewPacketReader(p.Data)
				id, a := r.VarInt()
				if a == nil {
					s.events = append(s.events, ftEvent{time.Now(), id, "spawn", append([]byte(nil), p.Data...)})
					if _, seen := s.spawnSeen[id]; !seen {
						s.spawnSeen[id] = time.Now()
					}
				}
			case posIDs.PlayMoveEntityPos, posIDs.PlayMoveEntityPosRot,
				posIDs.PlayEntityTeleportCB, posIDs.PlayMoveEntityRot:
				r := protocol.NewPacketReader(p.Data)
				id, a := r.VarInt()
				if a == nil {
					kind := "movepos"
					switch p.ID {
					case posIDs.PlayMoveEntityPosRot:
						kind = "moveposrot"
					case posIDs.PlayEntityTeleportCB:
						kind = "absolute"
					case posIDs.PlayMoveEntityRot:
						kind = "moverot"
					}
					s.events = append(s.events, ftEvent{time.Now(), id, kind, append([]byte(nil), p.Data...)})
				}
			}
			s.mu.Unlock()
			switch p.ID {
			case server.IDPlayKeepAliveCB:
				err = pw.WritePacket(server.IDPlayKeepAliveSB, p.Data)
			case server.IDPlayChunkBatchDone:
				err = ackChunkBatch(pw)
			case server.IDPlaySyncPos:
				r := protocol.NewPacketReader(p.Data)
				var id int32
				id, err = r.VarInt()
				if err == nil {
					var b protocol.Buffer
					b.VarInt(id)
					err = pw.WritePacket(server.IDPlayTeleportConfirmSB, b.Bytes())
				}
			}
			if err != nil {
				s.mu.Lock()
				s.err = err
				s.mu.Unlock()
				return
			}
		}
	}()
	return s
}

// snapshot returns the recorded packets in arrival order without clearing,
// so a poll can rescan without consuming what a later window still needs.
func (s *ftCadenceSink) snapshot() []ftEvent {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]ftEvent(nil), s.events...)
}

func (s *ftCadenceSink) spawnTime(id int32) time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.spawnSeen[id]
}

// take hands the chat log to marker waits.
func (s *ftCadenceSink) take() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.chat
	s.chat = nil
	return out
}

func (s *ftCadenceSink) health() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var ids []string
	for id, n := range s.ids {
		ids = append(ids, strconv.Itoa(int(id))+":"+strconv.Itoa(n))
	}
	sort.Strings(ids)
	return fmt.Sprintf("packets=%d err=%v ids=[%s]", s.total, s.err, strings.Join(ids, " "))
}
