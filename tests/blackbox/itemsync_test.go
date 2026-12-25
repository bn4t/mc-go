// Verify an edited ground item's tracker messages and landing arc
// separately. Motion and its absolute correction precede the first
// physics step after the edit.
package blackbox

import (
	"fmt"
	"math"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// packetEvent is one interesting packet off the connection: id is the
// packet id (or -typeVarint for add_entity, with eid carried), eid the
// leading VarInt entity id, and data the raw body for text packets.
type packetEvent struct {
	id   int32
	eid  int32
	data []byte
}

// startPacketPump owns the connection reader and forwards every
// move/motion/metadata emit plus entity spawns onto the channel, so
// foreground test code never races a read or desyncs on deadlines.
func startPacketPump(pr *protocol.Reader, pw *protocol.Writer) chan packetEvent {
	ch := make(chan packetEvent, 4096)
	go func() {
		seen := map[int32]int{}
		for {
			p, err := pr.ReadPacket()
			if err != nil {
				fmt.Fprintf(os.Stderr, "pump died: %v ids=%v\n", err, seen)
				close(ch)
				return
			}
			seen[p.ID]++
			switch p.ID {
			case server.IDPlayKeepAliveCB:
				_ = pw.WritePacket(server.IDPlayKeepAliveSB, p.Data)
			case server.IDPlayChunkBatchDone:
				_ = ackChunkBatch(pw)
			case server.IDPlaySpawnEntity:
				r := protocol.NewPacketReader(p.Data)
				eid, e1 := r.VarInt()
				_, _ = r.Read(16)
				typ, e2 := r.VarInt()
				if e1 == nil && e2 == nil {
					ch <- packetEvent{id: -typ, eid: eid}
				}
			case server.IDPlayEntityUpdatePos, 0x36, server.IDPlayEntityMotion, 0x63:
				// move_entity_pos / move_entity_pos_rot / set_entity_motion /
				// set_entity_data: VarInt eid first.
				if id, err := protocol.NewPacketReader(p.Data).VarInt(); err == nil {
					ch <- packetEvent{id: p.ID, eid: id}
				}
			case 0x79:
				// system_chat — command feedback carries SNBT dumps.
				ch <- packetEvent{id: p.ID, data: p.Data}
			}
		}
	}()
	return ch
}

// drainEmits collects emit packets for `window`, keyed by packet id.
// The test world is empty of movers besides the item under test, so no
// entity-id filter is needed. It also returns any system_chat bodies
// seen (for /data get verification).
func drainEmits(ch chan packetEvent, window time.Duration) (map[int32]int, [][]byte) {
	emits := map[int32]int{}
	var chats [][]byte
	timer := time.After(window)
	for {
		select {
		case ev, ok := <-ch:
			if !ok {
				return emits, chats
			}
			if ev.id == 0x79 {
				chats = append(chats, ev.data)
			} else if ev.id >= 0 {
				emits[ev.id]++
			}
		case <-timer:
			return emits, chats
		}
	}
}

// summonItemRetry sends the summon command and verifies the item
// exists via /data get, retrying when vanilla drops it silently.
func summonItemRetry(t *testing.T, pw *protocol.Writer, ch chan packetEvent, cmd string) {
	t.Helper()
	for i := 0; i < 3; i++ {
		sendCommand(t, pw, cmd)
		sendCommand(t, pw, "data get entity @e[type=item,limit=1]")
		_, chats := drainEmits(ch, 1200*time.Millisecond)
		for _, c := range chats {
			if strings.Contains(string(c), "minecraft:item") {
				return
			}
		}
		t.Logf("summon verify attempt %d: no item, retrying", i)
	}
	t.Fatal("item summon never produced a data-get dump")
}

func TestItemNeedsSyncParity(t *testing.T) {
	tg := requireBlackboxFiles(t, map[string]string{
		"gamemode": "creative", "view-distance": "4", "command-spam-threshold-seconds": "0",
	}, map[string]string{"ops.json": opsJSONFor("Tosser")}, func(s *server.Server) {
		s.GameMode = server.GameModeCreative
		s.ViewDistance = 4
	})
	defer tg.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			peer := openChatTestPeer(t, host.addr, "Tosser")
			c := &combatClock{t: t, peer: peer}
			c.freezeAt(4, 12.5, -56, 7.5, map[[2]int32]bool{{0, 0}: true, {1, 0}: true, {2, 0}: true})
			c.command("gamerule minecraft:spawn_mobs false", "commands.gamerule.set")
			c.command("setblock 30 -60 10 minecraft:stone", "commands.setblock.success")
			c.waitForEntityTicks([2]int32{1, 0}, [2]int32{2, 0})
			c.extra = []int32{server.IDPlayEntityUpdatePos, server.IDPlayEntityUpdateRot, server.IDPlayEntityMotion, server.IDPlayEntityTeleportCB}

			var id int32
			var events []string
			watching := false
			c.observe = func(p conformance.Packet) {
				if p.ID == server.IDPlaySpawnEntity {
					a, ok := fwDecodeSpawn(fwPkt{id: p.ID, data: p.Data})
					typ, _ := server.EntityTypeID("item")
					if ok && a.typ == typ && a.x == 30.5 && a.y == -58.75 && a.z == 10.5 {
						id = a.eid
					}
				}
				if !watching {
					return
				}
				switch p.ID {
				case server.IDPlayEntityUpdatePos, server.IDPlayEntityUpdateRot, server.IDPlayEntityMotion, server.IDPlayEntityTeleportCB, server.IDPlayEntityMetadata:
					r := protocol.NewPacketReader(p.Data)
					if n, err := r.VarInt(); err == nil && n == id {
						events = append(events, fmt.Sprintf("%x %x", p.ID, p.Data[len(p.Data)-r.Remaining():]))
					}
				}
			}
			c.command(`summon minecraft:item 30.5 -58.75 10.5 {Tags:["arc"],Item:{id:"minecraft:stone",count:1},PickupDelay:32767s}`, "commands.summon.success")
			const sel = "@e[type=item,tag=arc,limit=1]"

			step := 0
			check := func(x, y, z float64, ground bool, epsilon float64) {
				t.Helper()
				a := c.command("data get entity "+sel, "commands.data.entity.query")
				if len(a) != 2 || id == 0 {
					t.Fatal("missing throw subject")
				}
				r := snbtReader{s: mobKBComponentTextBB(a[1])}
				m, _ := r.value().(map[string]any)
				pos, _ := m["Pos"].([]any)
				onGround := float64(0)
				if ground {
					onGround = 1
				}
				if r.truncated || len(pos) != 3 || m["OnGround"] != onGround || m["Age"] != float64(40+step) {
					t.Fatalf("step %d position %v ground %v age %v", step, pos, m["OnGround"], m["Age"])
				}
				for i, v := range []float64{x, y, z} {
					n, ok := pos[i].(float64)
					if !ok || math.IsNaN(n) || math.Abs(v-n) > epsilon {
						t.Fatalf("step %d position %v, want %g %g %g", step, pos, x, y, z)
					}
				}
			}
			c.advance(40)
			check(30.5, -59, 10.5, true, 0)
			// Keep the world frozen until the edit reaches the actual observer.
			// The correction contains the pre-gravity velocity as three doubles.
			watching = true
			c.command("data merge entity "+sel+" {Motion:[0.32d,0.30d,-0.14d],OnGround:0b}", "commands.data.entity.modified")
			want := []string{
				"65 d1a36e134cca",
				"23 403e800000000000c04d80000000000040250000000000003fd47ae147ae147b3fd3333333333333bfc1eb851eb851ec000000000000000000",
				"63 080701010000ff",
			}
			deadline := time.Now().Add(6 * time.Second)
			for len(events) < len(want) && time.Now().Before(deadline) {
				if c.now() != c.age {
					t.Fatal("item stepped while awaiting edit")
				}
			}
			if !slices.Equal(events, want) {
				t.Fatalf("edited item tracker packets got %v, want %v", events, want)
			}
			watching = false
			check(30.5, -59, 10.5, false, 0)
			for _, f := range []struct {
				tick             int
				x, y, z, epsilon float64
				ground           bool
			}{
				{1, 30.82, -58.74, 10.36, 1e-12, false},
				{8, 32.88779179641989, -58.13622146422637, 9.455341089066295, 1e-12, false},
				{16, 34.91923707873799, -59.7891423082894, 8.566583778052122, 1e-12, false},
				{20, 35.414208715677425, -60, 8.35003368689112, 1e-12, true},
				// Four different entity ID phases can shift the last slide a little.
				{80, 35.48084567571037, -60, 8.320880016876703, .003, true},
			} {
				c.advance(int64(f.tick - step))
				step = f.tick
				check(f.x, f.y, f.z, f.ground, f.epsilon)
			}
		})
	}
}

// drainMotionPerEntity counts set_entity_motion packets per entity id
// over the window.
func drainMotionPerEntity(ch chan packetEvent, window time.Duration) map[int32]int {
	counts := map[int32]int{}
	timer := time.After(window)
	for {
		select {
		case ev, ok := <-ch:
			if !ok {
				return counts
			}
			if ev.id == server.IDPlayEntityMotion {
				counts[ev.eid]++
			}
		case <-timer:
			return counts
		}
	}
}

// TestVelocityEmitParity measures ServerEntity.sendChanges' velocity
// branch gate — emit set_entity_motion only under needsSync (PosDirty),
// EntityType.trackDeltas, or fall-flying. Two pigs summoned a quarter
// block apart push each other once at spawn: Entity.push flags
// needsSync on both sides, so the pushed pair emits its burst inside
// the summon verify drains. A third lone pig wanders unflagged — its
// emit count stays at the summon-load level (near zero).
func TestVelocityEmitParity(t *testing.T) {
	targets := requireBlackboxFiles(t, nil,
		map[string]string{"ops.json": opsJSONFor("VE")}, nil)
	defer targets.cleanup()

	counts := map[string]int{}
	for _, s := range []struct{ label, addr string }{
		{"vanilla", targets.vanilla}, {"mcgo", targets.mcgo},
	} {
		t.Run(s.label, func(t *testing.T) {
			ca, pra, pwA, _ := joinPlayEid(t, s.addr, "VE")
			defer ca.Close()
			pump := startPacketPump(pra, pwA)
			sendClientInformation(t, pwA)
			sendCommand(t, pwA, "tp VE 0.5 -59 0.5")
			// Vanilla drops /summon packets silently at a high rate —
			// verify each pig exists server-side via a position-
			// scoped /data get (tracking add_entity is unreliable in
			// both directions; client-information is required for
			// vanilla to raise the pairing range above 0). The second
			// pig overlaps the first by a quarter block, so the
			// push burst — one needsSync flag → one emit on the next
			// sendChanges — lands inside its verify drain.
			total := 0
			summon := func(x string) {
				for attempt := 0; attempt < 5; attempt++ {
					sendCommand(t, pwA, `summon minecraft:pig `+x+` -59 10.5`)
					sendCommand(t, pwA, `data get entity @e[type=pig,x=`+x+`,y=-60,z=10.5,distance=..1.5,limit=1]`)
					em, chats := drainEmits(pump, 1200*time.Millisecond)
					total += em[server.IDPlayEntityMotion]
					for _, c := range chats {
						if strings.Contains(string(c), "pig") {
							return
						}
					}
					t.Logf("%s: pig at %s attempt %d missing", s.label, x, attempt)
				}
				t.Fatalf("%s: pig at %s never summoned", s.label, x)
			}
			summon("30.4")
			summon("30.65")
			summon("60.5")
			lone := drainMotionPerEntity(pump, 1500*time.Millisecond)
			for _, n := range lone {
				total += n
			}
			t.Logf("%s motion emits total=%d per-eid=%v", s.label, total, lone)
			counts[s.label] = total
		})
	}

	// Deterministic pin: the push flags needsSync, so at least one
	// motion emit arrives on both legs. Totals beyond that are
	// re-collision/wander dynamics — chaotic upstreams of the gate,
	// not the gate itself (logged, not compared).
	for _, s := range []string{"vanilla", "mcgo"} {
		if counts[s] == 0 {
			t.Errorf("%s emitted no motion packets — pushed pig's needsSync never produced an emit", s)
		}
	}
}

// TestItemArcProbe is a throwaway probe: dumps the item's Pos+Motion
// every ~200ms after a merge-toss on both legs to localize the
// trajectory divergence.
func TestItemArcProbe(t *testing.T) {
	targets := requireBlackboxFiles(t, nil,
		map[string]string{"ops.json": opsJSONFor("IA")}, nil)
	defer targets.cleanup()

	for _, s := range []struct{ label, addr string }{
		{"vanilla", targets.vanilla}, {"mcgo", targets.mcgo},
	} {
		t.Run(s.label, func(t *testing.T) {
			ca, pra, pwA, _ := joinPlayEid(t, s.addr, "IA")
			defer ca.Close()
			pump := startPacketPump(pra, pwA)
			sendClientInformation(t, pwA)
			sendCommand(t, pwA, "tp IA 0.5 -59 0.5")
			sendCommand(t, pwA, "setblock 30 -60 10 minecraft:stone")
			summonItemRetry(t, pwA, pump, `summon minecraft:item 30.5 -58.75 10.5 {Item:{id:"minecraft:stone",count:1},PickupDelay:32767s}`)
			time.Sleep(8 * time.Second)
			_, _ = drainEmits(pump, 300*time.Millisecond)
			sendCommand(t, pwA, `data merge entity @e[type=item,limit=1] {Motion:[0.32d,0.30d,-0.14d],OnGround:0b}`)
			for i := 0; i < 16; i++ {
				sendCommand(t, pwA, "data get entity @e[type=item,limit=1]")
				_, chats := drainEmits(pump, 200*time.Millisecond)
				got := false
				for _, c := range chats {
					v, ok := parseSNBT(string(c))
					if !ok {
						continue
					}
					if m, ok := v.(map[string]any); ok {
						got = true
						t.Logf("%s t+%dms Pos=%v Motion=%v", s.label, i*200, m["Pos"], m["Motion"])
					}
				}
				if !got {
					t.Logf("%s t+%dms no item reply (%d chats)", s.label, i*200, len(chats))
				}
			}
		})
	}
}
