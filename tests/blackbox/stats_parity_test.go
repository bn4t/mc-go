package blackbox

import (
	"context"
	"math"
	"net"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

// statEntry is one decoded Award Statistics row.
type statEntry struct {
	cat, id, val int32
}

// statsPhase is everything one request produced: the emitted rows in
// wire order.
type statsPhase struct {
	rows []statEntry
}

func TestAwardStatisticsWireParity(t *testing.T) {
	targets := requireBlackbox(t)
	defer targets.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			const awardStats = 0x03
			peer := openChatTestPeer(t, target.addr, "StatisticsWire")
			ctx, cancel := context.WithTimeout(t.Context(), 7*time.Second)
			defer cancel()
			var count int32
			for request := 0; request < 2; {
				sendChatWirePacket(t, peer, server.IDPlayClientStatusSB, []byte{1})
				p, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool {
					return p.ID == awardStats || p.ID == server.IDPlayDisconnect
				})
				if err != nil || p.ID != awardStats {
					t.Fatalf("statistics request yielded packet %#x, error %v", p.ID, err)
				}
				r := protocol.NewPacketReader(p.Data)
				n, err := r.VarInt()
				if err != nil || (n != 0 && n != 4) {
					t.Fatalf("statistics row count = %d, error %v, body %x", n, err, p.Data)
				}
				if n == 4 {
					var current int32
					for i, id := range []int32{4, 1, 3, 2} {
						cat, e1 := r.VarInt()
						wireID, e2 := r.VarInt()
						value, e3 := r.VarInt()
						if e1 != nil || e2 != nil || e3 != nil || cat != 8 || wireID != id || value <= count || (i > 0 && value != current) {
							t.Fatalf("statistics row %d = (%d, %d, %d), prior count %d, body %x", i, cat, wireID, value, count, p.Data)
						}
						current = value
					}
					count = current
					request++
				}
				if r.Remaining() != 0 {
					t.Fatalf("trailing statistics data in %x", p.Data)
				}
				if request < 2 {
					select {
					case <-ctx.Done():
						t.Fatal(ctx.Err())
					case <-time.After(50 * time.Millisecond):
					}
				}
			}
		})
	}
}

func TestPlayerInputJumpStatWireParity(t *testing.T) {
	const name, awardStats = "JumpInputWire", 0x03
	targets := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor(name)}, nil)
	defer targets.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			peer := openChatTestPeer(t, target.addr, name)
			capturePlayCommand(t, peer, "setblock 0 69 0 stone")
			capturePlayCommand(t, peer, "tp @s 0.5 70 0.5", server.IDPlaySyncPos)
			if err := peer.Move(.5, 70, .5, 0, 0, true); err != nil {
				t.Fatal(err)
			}
			jump, _ := server.CustomStatID("jump")
			check := func(want int32) {
				t.Helper()
				sendChatWirePacket(t, peer, server.IDPlayClientStatusSB, []byte{1})
				ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
				defer cancel()
				p, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool {
					return p.ID == awardStats || p.ID == server.IDPlayDisconnect
				})
				if err != nil || p.ID != awardStats {
					t.Fatalf("statistics request yielded packet %#x, error %v", p.ID, err)
				}
				r := protocol.NewPacketReader(p.Data)
				n, err := r.VarInt()
				if err != nil || n < 0 || n > 1024 {
					t.Fatalf("invalid statistics count %d, error %v, body %x", n, err, p.Data)
				}
				var rows, value int32
				for range n {
					category, categoryErr := r.VarInt()
					id, idErr := r.VarInt()
					count, countErr := r.VarInt()
					if categoryErr != nil || idErr != nil || countErr != nil {
						t.Fatalf("truncated statistics row in %x", p.Data)
					}
					if category == 8 && id == jump {
						rows++
						value = count
					}
				}
				if r.Remaining() != 0 || (want == 0 && rows != 0) || (want != 0 && (rows != 1 || value != want)) {
					t.Fatalf("jump statistics got %d rows with value %d and %d trailing bytes, want value %d", rows, value, r.Remaining(), want)
				}
			}
			check(0)
			sendChatWirePacket(t, peer, server.IDPlayPlayerInputSB, []byte{0x90})
			check(0)
			if err := peer.Move(.5, 70.42, .5, 0, 0, false); err != nil {
				t.Fatal(err)
			}
			check(1)
			sendChatWirePacket(t, peer, server.IDPlayPlayerInputSB, []byte{0})
			check(0)
		})
	}
}

// drainStats reads until the Award Statistics packet arrives, keeping
// the connection alive (keepalives echoed, teleports confirmed) and
// reporting the last SyncPos position it saw.
func drainStats(t *testing.T, c net.Conn, pr *protocol.Reader, pw *protocol.Writer, pos *[3]float64, timeout time.Duration) []statEntry {
	t.Helper()
	var sb protocol.Buffer
	sb.VarInt(1)
	if err := pw.WritePacket(server.IDPlayClientStatusSB, sb.Bytes()); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		_ = c.SetReadDeadline(time.Now().Add(time.Until(deadline)))
		p, err := pr.ReadPacket()
		if err != nil {
			break
		}
		switch p.ID {
		case server.IDPlayKeepAliveCB:
			var kb protocol.Buffer
			kb.Raw(p.Data)
			_ = pw.WritePacket(server.IDPlayKeepAliveSB, kb.Bytes())
		case server.IDPlaySyncPos:
			r := protocol.NewPacketReader(p.Data)
			if id, err := r.VarInt(); err == nil {
				if x, err := r.Double(); err == nil {
					y, _ := r.Double()
					z, _ := r.Double()
					pos[0], pos[1], pos[2] = x, y, z
				}
				var b protocol.Buffer
				b.VarInt(id)
				_ = pw.WritePacket(server.IDPlayTeleportConfirmSB, b.Bytes())
			}
		case 0x03: // play clientbound award_stats (fixed id on 26.2)
			r := protocol.NewPacketReader(p.Data)
			n, err := r.VarInt()
			if err != nil {
				t.Fatalf("stats count: %v", err)
			}
			rows := make([]statEntry, 0, n)
			for i := int32(0); i < n; i++ {
				cat, e1 := r.VarInt()
				id, e2 := r.VarInt()
				val, e3 := r.VarInt()
				if e1 != nil || e2 != nil || e3 != nil {
					t.Fatalf("stats row %d: %v %v %v", i, e1, e2, e3)
				}
				rows = append(rows, statEntry{cat, id, val})
			}
			return rows
		}
	}
	t.Fatal("no Award Statistics packet within deadline")
	return nil
}

// drainAlive keeps the session fed for d seconds (keepalive echo +
// teleport confirm) and reports the latest SyncPos.
func drainAlive(t *testing.T, c net.Conn, pr *protocol.Reader, pw *protocol.Writer, pos *[3]float64, d time.Duration) {
	t.Helper()
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		_ = c.SetReadDeadline(time.Now().Add(time.Until(deadline)))
		p, err := pr.ReadPacket()
		if err != nil {
			break
		}
		switch p.ID {
		case server.IDPlayKeepAliveCB:
			var kb protocol.Buffer
			kb.Raw(p.Data)
			_ = pw.WritePacket(server.IDPlayKeepAliveSB, kb.Bytes())
		case server.IDPlaySyncPos:
			r := protocol.NewPacketReader(p.Data)
			if id, err := r.VarInt(); err == nil {
				if x, err := r.Double(); err == nil {
					y, _ := r.Double()
					z, _ := r.Double()
					pos[0], pos[1], pos[2] = x, y, z
				}
				var b protocol.Buffer
				b.VarInt(id)
				_ = pw.WritePacket(server.IDPlayTeleportConfirmSB, b.Bytes())
			}
		}
	}
}

// runStatsScenario executes the join → drop → mine → walk script on one
// target and returns the four emitted stats packets in order.
func runStatsScenario(t *testing.T, label, addr string) []statsPhase {
	t.Helper()
	c, pr, pw := joinPlayQuietView(t, addr, "StatMan", 2)
	defer c.Close()
	if err := c.SetDeadline(time.Now().Add(120 * time.Second)); err != nil {
		t.Fatal(err)
	}

	var pos [3]float64
	var entityID int32
	var synced, ready bool
	session := playSession{conn: c, pr: pr, pw: pw}
	readUntil(t, "stats Play readiness", session, func(p protocol.Packet) bool {
		r := protocol.NewPacketReader(p.Data)
		switch p.ID {
		case server.IDPlayJoinGame:
			id, err := r.Int()
			if err != nil || id <= 0 {
				t.Fatalf("stats Play Login entity %d: %v", id, err)
			}
			entityID = id
		case server.IDPlaySyncPos:
			known := [3]bool{synced, synced, synced}
			id, resolved, known, ok := resolveSinkTeleport(p.Data, pos, known)
			if !ok || known != [3]bool{true, true, true} {
				t.Fatalf("stats opening Sync Position must resolve to an absolute pose: %x", p.Data)
			}
			pos, synced = resolved, true
			if err := pw.WritePacket(server.IDPlayTeleportConfirmSB, protocol.AppendVarInt(nil, id)); err != nil {
				t.Fatal(err)
			}
		case server.IDPlayUpdateAttributes:
			id, err := r.VarInt()
			if err != nil {
				t.Fatal(err)
			}
			ready = ready || (entityID != 0 && id == entityID)
		}
		// The self attribute report follows the initial terrain burst.
		return synced && ready
	})
	t.Logf("%s stats Play ready at %v for entity %d", label, pos, entityID)
	if err := pw.WritePacket(server.IDPlayPlayerLoadedSB, nil); err != nil {
		t.Fatal(err)
	}
	var out []statsPhase

	drainAlive(t, c, pr, pw, &pos, 1400*time.Millisecond)
	out = append(out, statsPhase{drainStats(t, c, pr, pw, &pos, 5*time.Second)})

	// A successful give puts one dirt into the selected hotbar slot. It
	// does not record a voluntary throw before the Q action.
	dirtID, _ := world.ItemID("dirt")
	dropID, _ := server.CustomStatID("drop")
	sendCommand(t, pw, "give @s dirt")
	if err := c.SetReadDeadline(time.Now().Add(15 * time.Second)); err != nil {
		t.Fatal(err)
	}
	var gave, selected bool
	readUntil(t, "give dirt and selected slot", session, func(p protocol.Packet) bool {
		if p.ID == server.IDPlaySystemChatCB {
			component, err := compactSaveComponent(conformance.Packet{ID: p.ID, Data: p.Data})
			if err != nil {
				t.Fatal(err)
			}
			if component["translate"] == "commands.give.success.single" {
				gave = true
				t.Logf("%s Give receipt %x", label, p.Data)
			}
		} else if item, ok := statsSelectedSlot(t, p); ok && item.ID == dirtID && item.Count == 1 {
			selected = true
			t.Logf("%s selected dirt x1 packet %#x %x", label, p.ID, p.Data)
		}
		return gave && selected
	})
	beforeDrop := drainStats(t, c, pr, pw, &pos, 5*time.Second)
	checkStatsDrop(t, label+" after Give and before Q", beforeDrop, dirtID, dropID, 0)

	sendDig(t, pw, 4, 0, 0, 0, 1) // drop one held item
	drainAlive(t, c, pr, pw, &pos, 500*time.Millisecond)
	afterDrop := drainStats(t, c, pr, pw, &pos, 5*time.Second)
	checkStatsDrop(t, label+" after one Q", afterDrop, dirtID, dropID, 1)
	out = append(out, statsPhase{afterDrop})

	// Break the supporting dirt and report the fall a real client makes
	// into the hole. Tie the pickup receipt to the mined item entity.
	bx, by, bz := int32(math.Floor(pos[0])), int32(math.Floor(pos[1]))-1, int32(math.Floor(pos[2]))
	sendCommand(t, pw, "setblock "+itoa(bx)+" "+itoa(by)+" "+itoa(bz)+" dirt")
	drainAlive(t, c, pr, pw, &pos, 300*time.Millisecond)
	sendDig(t, pw, 0, bx, by, bz, 2)
	sendDig(t, pw, 2, bx, by, bz, 3)
	if err := c.SetReadDeadline(time.Now().Add(15 * time.Second)); err != nil {
		t.Fatal(err)
	}
	itemType, _ := server.EntityTypeID("item")
	var minedItem int32
	var broken bool
	readUntil(t, "mined dirt item and air update", session, func(p protocol.Packet) bool {
		r := protocol.NewPacketReader(p.Data)
		switch p.ID {
		case server.IDPlaySpawnEntity:
			id, idErr := r.VarInt()
			_, uuidErr := r.UUID()
			kind, kindErr := r.VarInt()
			x, xErr := r.Double()
			y, yErr := r.Double()
			z, zErr := r.Double()
			if idErr != nil || uuidErr != nil || kindErr != nil || xErr != nil || yErr != nil || zErr != nil {
				t.Fatalf("malformed mined item spawn %x", p.Data)
			}
			if kind == itemType && int32(math.Floor(x)) == bx && int32(math.Floor(y)) == by && int32(math.Floor(z)) == bz {
				minedItem = id
				t.Logf("%s mined item entity %d at %v", label, id, [3]float64{x, y, z})
			}
		case server.IDPlayBlockUpdateCB:
			x, y, z, posErr := r.Position()
			block, blockErr := r.VarInt()
			if posErr != nil || blockErr != nil {
				t.Fatalf("malformed mining block update %x", p.Data)
			}
			broken = broken || (x == bx && y == by && z == bz && block == int32(world.Air))
		}
		return minedItem != 0 && broken
	})
	if err := sendMovePosRot(pw, pos[0], pos[1]-1, pos[2]); err != nil {
		t.Fatal(err)
	}
	p := readUntil(t, "take mined dirt item", session, func(p protocol.Packet) bool {
		if p.ID != server.IDPlayTakeItem {
			return false
		}
		r := protocol.NewPacketReader(p.Data)
		item, itemErr := r.VarInt()
		collector, collectorErr := r.VarInt()
		count, countErr := r.VarInt()
		if itemErr != nil || collectorErr != nil || countErr != nil || r.Remaining() != 0 {
			t.Fatalf("malformed Take Item Entity %x", p.Data)
		}
		return item == minedItem && collector == entityID && count == 1
	})
	t.Logf("%s Take Item Entity %x", label, p.Data)
	// Restore the original walking height after observing the pickup.
	if err := sendMovePosRot(pw, pos[0], pos[1], pos[2]); err != nil {
		t.Fatal(err)
	}
	out = append(out, statsPhase{drainStats(t, c, pr, pw, &pos, 5*time.Second)})

	// Two short walks.
	_ = sendMovePosRot(pw, pos[0]+0.5, pos[1], pos[2])
	drainAlive(t, c, pr, pw, &pos, 300*time.Millisecond)
	_ = sendMovePosRot(pw, pos[0]+1.0, pos[1], pos[2])
	drainAlive(t, c, pr, pw, &pos, 400*time.Millisecond)
	out = append(out, statsPhase{drainStats(t, c, pr, pw, &pos, 5*time.Second)})
	return out
}

func statsSelectedSlot(t *testing.T, p protocol.Packet) (server.ItemStack, bool) {
	t.Helper()
	r := protocol.NewPacketReader(p.Data)
	switch p.ID {
	case server.IDPlaySetPlayerInventory:
		if slot, err := r.VarInt(); err != nil || slot != 0 {
			return server.ItemStack{}, false
		}
	case server.IDPlayContainerSlot:
		window, windowErr := r.VarInt()
		_, stateErr := r.VarInt()
		slot, slotErr := r.Short()
		if windowErr != nil || stateErr != nil || slotErr != nil || window != 0 || slot != 36 {
			return server.ItemStack{}, false
		}
	case server.IDPlayContainerContent:
		window, windowErr := r.VarInt()
		_, stateErr := r.VarInt()
		count, countErr := r.VarInt()
		if windowErr != nil || stateErr != nil || countErr != nil || window != 0 || count <= 36 {
			return server.ItemStack{}, false
		}
		for i := 0; i < 36; i++ {
			if _, err := readSlotBB(r); err != nil {
				t.Fatalf("inventory slot %d: %v", i, err)
			}
		}
	default:
		return server.ItemStack{}, false
	}
	item, err := readSlotBB(r)
	if err != nil {
		t.Fatal(err)
	}
	return item, true
}

func checkStatsDrop(t *testing.T, label string, rows []statEntry, dirtID, dropID, count int32) {
	t.Helper()
	t.Logf("%s Award Statistics rows %+v", label, rows)
	for _, want := range [...]statEntry{{5, dirtID, count}, {8, dropID, count}} {
		var got []int32
		for _, row := range rows {
			if row.cat == want.cat && row.id == want.id {
				got = append(got, row.val)
			}
		}
		if (count == 0 && len(got) != 0) || (count != 0 && (len(got) != 1 || got[0] != count)) {
			t.Errorf("%s counter %d/%d values %v, want no row or one row of %d", label, want.cat, want.id, got, count)
		}
	}
}

// isTimedStat marks the tick-driven custom counters whose absolute
// value legitimately differs between two live runs.
func isTimedStat(r statEntry) bool {
	return r.cat == 8 && (r.id == 1 || r.id == 2 || r.id == 3 || r.id == 4 || r.id == 5)
}

// TestStatsParity compares Award Statistics emit order and increments
// between vanilla and mc-go. Time-family counters (ticks elapsed) can't
// be value-compared across two live runs, so the test pins: the exact
// (category,id) sequence each packet emits, the value of every
// event-driven counter, and that the four time counters always share
// one tick count.
func TestStatsParity(t *testing.T) {
	tg := requireBlackboxFiles(t, map[string]string{"gamemode": "survival"}, map[string]string{
		"ops.json": opsJSONFor("StatMan"),
	}, func(s *server.Server) {
		s.GameMode = server.GameModeSurvival
	})
	defer tg.cleanup()
	defer func() {
		if t.Failed() {
			vanillaLogTail(t)
		}
	}()

	want := runStatsScenario(t, "official", tg.vanilla)
	got := runStatsScenario(t, "Go", tg.mcgo)

	if len(want) != len(got) {
		t.Fatalf("phase count: vanilla %d mc-go %d", len(want), len(got))
	}
	for i := range want {
		wr, gr := want[i].rows, got[i].rows
		if len(wr) != len(gr) {
			t.Fatalf("phase %d row count: vanilla %v, mc-go %v", i, wr, gr)
		}
		for j := range wr {
			if wr[j].cat != gr[j].cat || wr[j].id != gr[j].id {
				t.Fatalf("phase %d row %d key: vanilla %d:%d, mc-go %d:%d (vanilla %v / mc-go %v)",
					i, j, wr[j].cat, wr[j].id, gr[j].cat, gr[j].id, wr, gr)
			}
			if isTimedStat(wr[j]) {
				if wr[j].val <= 0 || gr[j].val <= 0 {
					t.Fatalf("phase %d row %d nonpositive timed stat", i, j)
				}
				continue
			}
			if wr[j].val != gr[j].val {
				t.Errorf("phase %d row %d:%d: vanilla %d, mc-go %d",
					i, wr[j].cat, wr[j].id, wr[j].val, gr[j].val)
			}
		}
	}
}
