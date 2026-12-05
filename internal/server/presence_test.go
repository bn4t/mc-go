package server

import (
	"testing"
	"time"

	"mc-go/internal/protocol"
)

// decodeInfoAdd mirrors encodePlayerInfoAdd field by field.
func decodeInfoAdd(t *testing.T, data []byte) (byte, []playerEntry) {
	t.Helper()
	r := protocol.NewPacketReader(data)
	act, err := r.Byte()
	if err != nil {
		t.Fatalf("actions: %v", err)
	}
	n, err := r.VarInt()
	if err != nil || n < 0 || n > 128 {
		t.Fatalf("count = %d, err %v", n, err)
	}
	out := make([]playerEntry, 0, n)
	for i := int32(0); i < n; i++ {
		var e playerEntry
		if e.uuid, err = r.UUID(); err != nil {
			t.Fatalf("entry %d uuid: %v", i, err)
		}
		if e.name, err = r.String(); err != nil {
			t.Fatalf("entry %d name: %v", i, err)
		}
		if _, err := r.VarInt(); err != nil { // properties (empty)
			t.Fatalf("entry %d props: %v", i, err)
		}
		if _, err := r.Bool(); err != nil { // initialize chat: no signature data
			t.Fatalf("entry %d chat: %v", i, err)
		}
		if e.gamemode, err = r.VarInt(); err != nil {
			t.Fatalf("entry %d gamemode: %v", i, err)
		}
		if e.listed, err = r.Bool(); err != nil {
			t.Fatalf("entry %d listed: %v", i, err)
		}
		if e.latency, err = r.VarInt(); err != nil {
			t.Fatalf("entry %d latency: %v", i, err)
		}
		if _, err := r.Bool(); err != nil { // display name present
			t.Fatalf("entry %d display name: %v", i, err)
		}
		if _, err := r.VarInt(); err != nil { // list priority
			t.Fatalf("entry %d priority: %v", i, err)
		}
		if _, err := r.Bool(); err != nil { // hat visible
			t.Fatalf("entry %d hat: %v", i, err)
		}
		out = append(out, e)
	}
	if r.Remaining() != 0 {
		t.Fatalf("trailing = %d", r.Remaining())
	}
	return act, out
}

func TestPlayerInfoEncodingRoundTrip(t *testing.T) {
	body := encodePlayerInfoAdd([]playerEntry{
		{uuid: offlineUUID("Alice"), name: "Alice", gamemode: 1, listed: true},
		{uuid: offlineUUID("Bob"), name: "Bob", gamemode: 1, listed: true, latency: 5},
	})
	act, entries := decodeInfoAdd(t, body)
	if act != infoActions {
		t.Fatalf("actions = %#x, want %#x", act, infoActions)
	}
	if len(entries) != 2 || entries[0].name != "Alice" || entries[1].name != "Bob" {
		t.Fatalf("entries = %+v", entries)
	}
	if entries[0].uuid != offlineUUID("Alice") || entries[0].gamemode != 1 || !entries[0].listed {
		t.Fatalf("alice = %+v", entries[0])
	}
	if entries[1].latency != 5 {
		t.Fatalf("bob latency = %d", entries[1].latency)
	}

	rm := encodePlayerInfoRemove([][16]byte{offlineUUID("Alice")})
	r := protocol.NewPacketReader(rm)
	n, err := r.VarInt()
	if err != nil || n != 1 {
		t.Fatalf("remove count = %d, err %v", n, err)
	}
	if u, err := r.UUID(); err != nil || u != offlineUUID("Alice") {
		t.Fatalf("remove uuid = %x, err %v", u, err)
	}
	if r.Remaining() != 0 {
		t.Fatalf("remove trailing = %d", r.Remaining())
	}
}

func TestPlayerInfoRemoveOnLeave(t *testing.T) {
	s := New("unused")
	ca, pra, _ := joinPlay(t, s, "Alice")
	defer ca.Close()
	drainJoinBurst(t, pra)

	cb, prb, _ := joinPlay(t, s, "Bob")
	drainJoinBurst(t, prb)
	// Bob's burst tail: Alice's row.
	waitPlayerInfo(t, prb, "Alice")
	drainToQuiet(t, prb)
	// Alice: join chat + Bob's row.
	waitSystemChat(t, pra, "Bob")
	bobInfo, err := waitPacket(t, pra, IDPlayPlayerInfoUpdate)
	if err != nil {
		t.Fatalf("alice info: %v", err)
	}
	_, entries := decodeInfoAdd(t, bobInfo.Data)
	if len(entries) != 1 || entries[0].name != "Bob" {
		t.Fatalf("entries = %+v", entries)
	}
	var bobUUID [16]byte
	s.sessions.Range(func(_, v any) bool {
		if v.(*Session).getName() == "Bob" {
			bobUUID = v.(*Session).getUUID()
			return false
		}
		return true
	})
	if entries[0].uuid != bobUUID {
		t.Fatalf("uuid = %x, want %x", entries[0].uuid, bobUUID)
	}

	_ = cb.Close()
	deadline := time.Now().Add(3 * time.Second)
	for {
		_ = ca.SetDeadline(time.Now().Add(500 * time.Millisecond))
		q, err := pra.ReadPacket()
		if err != nil {
			if time.Now().After(deadline) {
				t.Fatalf("no remove: %v", err)
			}
			continue
		}
		if q.ID != IDPlayPlayerInfoRemove {
			continue
		}
		r := protocol.NewPacketReader(q.Data)
		n, err := r.VarInt()
		if err != nil || n != 1 {
			t.Fatalf("remove count = %d, err %v", n, err)
		}
		u, err := r.UUID()
		if err != nil || u != bobUUID {
			t.Fatalf("remove uuid = %x, err %v (want %x)", u, err, bobUUID)
		}
		return
	}
}

func TestLatencyBroadcast(t *testing.T) {
	s := New("unused")
	cz, prz, _ := joinPlay(t, s, "Zoe")
	defer cz.Close()
	drainJoinBurst(t, prz)
	drainToQuiet(t, prz)
	ca, pra, _ := joinPlay(t, s, "Alice")
	defer ca.Close()
	drainJoinBurst(t, pra)
	waitPlayerInfo(t, pra, "Zoe")
	drainToQuiet(t, pra)
	drainToQuiet(t, prz)

	zoe := s.findSessionByName("Zoe")
	alice := s.findSessionByName("Alice")
	zoe.recordKeepAliveRoundTrip(168 * time.Millisecond)
	alice.recordKeepAliveRoundTrip(80 * time.Millisecond)

	s.simulationAction(func() {
		for range 600 {
			s.playerLatencyTickOwned()
		}
	})
	for _, sess := range []*Session{zoe, alice} {
		if packets, _ := outboundPending(sess); packets != 0 {
			t.Fatalf("latency broadcast was queued before tick 601: %d packets", packets)
		}
	}
	s.simulationAction(s.playerLatencyTickOwned)

	for _, reader := range []*protocol.Reader{prz, pra} {
		packet, err := reader.ReadPacket()
		if err != nil || packet.ID != IDPlayPlayerInfoUpdate {
			t.Fatalf("want Player Info Update, got %#x, %v", packet.ID, err)
		}
		body := protocol.NewPacketReader(packet.Data)
		action, err := body.Byte()
		if err != nil || action != infoLatency {
			t.Fatalf("want latency action, got %#x, %v", action, err)
		}
		count, err := body.VarInt()
		if err != nil || count != 2 {
			t.Fatalf("want two latency entries, got %d, %v", count, err)
		}
		for _, expected := range []struct {
			player *Session
			ms     int32
		}{
			{zoe, 42},
			{alice, 20},
		} {
			id, err := body.UUID()
			if err != nil || id != expected.player.getUUID() {
				t.Fatalf("latency UUID = %x, err %v, want %x", id, err, expected.player.getUUID())
			}
			ms, err := body.VarInt()
			if err != nil || ms != expected.ms {
				t.Fatalf("latency = %d, err %v, want %d", ms, err, expected.ms)
			}
		}
		if body.Remaining() != 0 {
			t.Fatalf("unexpected trailing bytes: %d", body.Remaining())
		}
	}
}

func TestPlayerInfoLatencySmoothingPreservesRoundTrip(t *testing.T) {
	var sess Session
	sess.recordKeepAliveRoundTrip(time.Second)
	if got := selfEntry(&sess).latency; got != 250 {
		t.Fatalf("initial latency = %d ms, want 250", got)
	}
	const second = 401*time.Millisecond + 900*time.Microsecond
	sess.recordKeepAliveRoundTrip(second)
	if got := selfEntry(&sess).latency; got != 287 {
		t.Fatalf("smoothed latency = %d ms, want 287", got)
	}
	if got := sess.latency(); got != second {
		t.Fatalf("raw round trip = %v, want %v", got, second)
	}
}
