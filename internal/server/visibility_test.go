package server

import (
	"testing"

	"mc-go/internal/protocol"
)

// trackExistingPlayer completes a 776 viewer's join while retaining the
// profile and teleport receipts. Existing entities first pair on movement.
// joinPlay already reports Player Loaded, while configurationBeforePlay
// leaves that packet to its caller.
func trackExistingPlayer(t *testing.T, r *protocol.Reader, w *protocol.Writer, name string, loaded bool) {
	t.Helper()
	var confirmed, listed bool
	for range 256 {
		pkt, err := r.ReadPacket()
		if err != nil {
			t.Fatal(err)
		}
		switch pkt.ID {
		case IDPlaySyncPos:
			id, err := protocol.NewPacketReader(pkt.Data).VarInt()
			if err != nil {
				t.Fatal(err)
			}
			if err := w.WritePacket(IDPlayTeleportConfirmSB, protocol.AppendVarInt(nil, id)); err != nil {
				t.Fatal(err)
			}
			confirmed = true
		case IDPlayPlayerInfoUpdate:
			listed = listed || containsStr(string(pkt.Data), name)
		case IDPlaySpawnEntity:
			body := protocol.NewPacketReader(pkt.Data)
			_, a := body.VarInt()
			uuid, b := body.UUID()
			if a != nil || b != nil || uuid == offlineUUID(name) {
				t.Fatalf("unexpected spawn before viewer movement: %x", pkt.Data)
			}
		case IDPlayChunkBatchDone:
			if !confirmed || !listed {
				t.Fatalf("join for %s: confirmed=%t listed=%t", name, confirmed, listed)
			}
			var ack protocol.Buffer
			ack.Float(maxChunkBatch)
			if err := w.WritePacket(IDPlayChunkBatchRecvSB, ack.Bytes()); err != nil {
				t.Fatal(err)
			}
			if !loaded {
				if err := w.WritePacket(IDPlayPlayerLoadedSB, nil); err != nil {
					t.Fatal(err)
				}
			}
			if err := w.WritePacket(IDPlayMoveStatusSB, []byte{1}); err != nil {
				t.Fatal(err)
			}
			return
		}
	}
	t.Fatal("missing first chunk batch")
}

// readSpawn skips to the next Spawn Entity packet.
func readSpawn(t *testing.T, pr *protocol.Reader, who string) (id, ty int32, uuid [16]byte, x, y, z float64) {
	t.Helper()
	for i := 0; i < 40; i++ {
		p, err := pr.ReadPacket()
		if err != nil {
			t.Fatalf("%s spawn stream: %v", who, err)
		}
		if p.ID != IDPlaySpawnEntity {
			continue
		}
		r := protocol.NewPacketReader(p.Data)
		var err2 error
		if id, err2 = r.VarInt(); err2 != nil {
			t.Fatalf("%s spawn id: %v", who, err2)
		}
		if uuid, err2 = r.UUID(); err2 != nil {
			t.Fatalf("%s spawn uuid: %v", who, err2)
		}
		if ty, err2 = r.VarInt(); err2 != nil {
			t.Fatalf("%s spawn type: %v", who, err2)
		}
		if x, err2 = r.Double(); err2 != nil {
			t.Fatalf("%s spawn x: %v", who, err2)
		}
		if y, err2 = r.Double(); err2 != nil {
			t.Fatalf("%s spawn y: %v", who, err2)
		}
		if z, err2 = r.Double(); err2 != nil {
			t.Fatalf("%s spawn z: %v", who, err2)
		}
		return id, ty, uuid, x, y, z
	}
	t.Fatalf("%s: no spawn entity", who)
	return 0, 0, [16]byte{}, 0, 0, 0
}

// readTeleport skips to the next Entity Teleport packet.
func readTeleport(t *testing.T, pr *protocol.Reader, who string) (id int32, x, y, z float64) {
	t.Helper()
	for i := 0; i < 60; i++ {
		p, err := pr.ReadPacket()
		if err != nil {
			t.Fatalf("%s teleport stream: %v", who, err)
		}
		if p.ID == IDPlayRemoveEntity {
			t.Fatalf("%s lost pairing before movement: %x", who, p.Data)
		}
		if p.ID != IDPlayEntityTeleportCB {
			continue
		}
		r := protocol.NewPacketReader(p.Data)
		var err2 error
		if id, err2 = r.VarInt(); err2 != nil {
			t.Fatalf("%s teleport id: %v", who, err2)
		}
		if x, err2 = r.Double(); err2 != nil {
			t.Fatalf("%s teleport x: %v", who, err2)
		}
		if y, err2 = r.Double(); err2 != nil {
			t.Fatalf("%s teleport y: %v", who, err2)
		}
		if z, err2 = r.Double(); err2 != nil {
			t.Fatalf("%s teleport z: %v", who, err2)
		}
		return id, x, y, z
	}
	t.Fatalf("%s: no entity teleport", who)
	return 0, 0, 0, 0
}

// readRemove skips to the next Remove Entities packet and returns its ids.
func readRemove(t *testing.T, pr *protocol.Reader, who string) []int32 {
	t.Helper()
	for i := 0; i < 60; i++ {
		p, err := pr.ReadPacket()
		if err != nil {
			t.Fatalf("%s remove stream: %v", who, err)
		}
		if p.ID != IDPlayRemoveEntity {
			continue
		}
		r := protocol.NewPacketReader(p.Data)
		n, err := r.VarInt()
		if err != nil {
			t.Fatalf("%s remove count: %v", who, err)
		}
		var out []int32
		for j := int32(0); j < n; j++ {
			v, err := r.VarInt()
			if err != nil {
				t.Fatalf("%s remove id: %v", who, err)
			}
			out = append(out, v)
		}
		return out
	}
	t.Fatalf("%s: no entity remove", who)
	return nil
}

// TestPlayerVisibilityOverWire proves remote players render: Bob spawns
// for Alice on join with his profile UUID and player type, Alice's
// moves teleport for Bob, and Bob's leave removes his entity for Alice.
func TestPlayerVisibilityOverWire(t *testing.T) {
	s := New("unused")
	// Both players start at (0.5, -60, 0.5). Leave the opening batch
	// unacknowledged to test which columns are eligible for tracking.
	s.gameRules["minecraft:respawn_radius"] = "0"
	ready := func(pr *protocol.Reader, pw *protocol.Writer) {
		t.Helper()
		sync, err := waitPacket(t, pr, IDPlaySyncPos)
		if err != nil {
			t.Fatal(err)
		}
		id, err := protocol.NewPacketReader(sync.Data).VarInt()
		if err != nil {
			t.Fatal(err)
		}
		if err := pw.WritePacket(IDPlayTeleportConfirmSB, protocol.AppendVarInt(nil, id)); err != nil {
			t.Fatal(err)
		}
		seen := make(map[[2]int32]bool)
		for {
			p, err := pr.ReadPacket()
			if err != nil {
				t.Fatal(err)
			}
			if p.ID == IDPlayChunkBatchDone {
				break
			}
			if p.ID != IDPlayChunkData {
				continue
			}
			r := protocol.NewPacketReader(p.Data)
			x, a := r.Int()
			z, b := r.Int()
			if a != nil || b != nil {
				t.Fatalf("bad column coordinates %v %v", a, b)
			}
			seen[[2]int32{x, z}] = true
		}
		if !seen[[2]int32{0, 0}] || !seen[[2]int32{1, 0}] || seen[[2]int32{-2, 0}] {
			t.Fatalf("unexpected opening columns %v", seen)
		}
	}
	ca, pra, pwa := joinPlay(t, s, "Alice")
	defer ca.Close()
	ready(pra, pwa)
	cb, prb, pwb := joinPlay(t, s, "Bob")
	defer cb.Close()
	ready(prb, pwb)

	// Bob's join announces to Alice: chat, tab-list row, then entity.
	if text := readChatPipe(t, pra); !containsStr(text, "Bob") {
		t.Fatalf("join text = %q", text)
	}
	if p, err := pra.ReadPacket(); err != nil || p.ID != IDPlayPlayerInfoUpdate {
		t.Fatalf("join info = %#x", p.ID)
	}
	bobID, bobTy, bobUUID, _, _, _ := readSpawn(t, pra, "alice sees bob")
	if bobTy != EntityTypePlayer {
		t.Fatalf("bob type = %d, want player %d", bobTy, EntityTypePlayer)
	}
	if bobUUID != offlineUUID("Bob") {
		t.Fatalf("bob uuid = %x, want profile", bobUUID)
	}
	if bobID < 2 {
		t.Fatalf("bob entity id = %d", bobID)
	}

	if _, err := waitPacket(t, pra, LatestVersion().IDs.PlayBundleDelimiter); err != nil {
		t.Fatal(err)
	}
	// Bob starts tracking existing players on his first accepted movement.
	if err := pwb.WritePacket(IDPlayMoveStatusSB, []byte{1}); err != nil {
		t.Fatal(err)
	}
	aliceID, aliceTy, aliceUUID, _, _, _ := readSpawn(t, prb, "bob sees alice")
	if aliceTy != EntityTypePlayer || aliceUUID != offlineUUID("Alice") {
		t.Fatalf("alice spawn = type %d uuid %x", aliceTy, aliceUUID)
	}
	if aliceID == bobID {
		t.Fatal("alice and bob share an entity id")
	}

	// Alice moves; Bob's client is teleported to match.
	var mv protocol.Buffer
	mv.Double(20.5)
	mv.Double(66)
	mv.Double(8.5)
	mv.Float(0)
	mv.Float(0)
	mv.Bool(true)
	if err := pwa.WritePacket(IDPlayMovePosRotSB, mv.Bytes()); err != nil {
		t.Fatal(err)
	}
	tid, tx, ty, tz := readTeleport(t, prb, "bob tracks alice")
	if tid != aliceID || tx != 20.5 || ty != 66 || tz != 8.5 {
		t.Fatalf("teleport = %d %v,%v,%v, want %d 20.5,66,8.5", tid, tx, ty, tz, aliceID)
	}

	// Stay within 32 blocks in both directions. Bob only has column 1
	// of the two targets, so Alice disappears in -2 and returns in 1.
	sendPosRot(t, pwa, -19.5, 66, 8.5, 0, 0, true)
	if lost := readRemove(t, prb, "bob loses alice"); len(lost) != 1 || lost[0] != aliceID {
		t.Fatalf("lost %v, want Alice %d", lost, aliceID)
	}
	sendPosRot(t, pwa, 20.5, 66, 8.5, 0, 0, true)
	id, kind, uuid, x, y, z := readSpawn(t, prb, "bob sees alice return")
	if id != aliceID || kind != EntityTypePlayer || uuid != aliceUUID || x != -19.5 || y != 66 || z != 8.5 {
		t.Fatalf("return id=%d type=%d uuid=%x at %v %v %v", id, kind, uuid, x, y, z)
	}

	// A new observer gets the tracker's previous position. This pipe
	// server has no game loop, so advance Alice through a tracker interval.
	s.simulationAction(func() {
		player := s.sessionForEntityID(aliceID)
		if player == nil {
			t.Fatal("Alice left before tracker update")
		}
		for range 2 {
			s.playerHeadTrackingTick(player)
		}
	})
	tid, tx, ty, tz = readTeleport(t, prb, "bob sees alice update")
	if tid != aliceID || tx != 20.5 || ty != 66 || tz != 8.5 {
		t.Fatalf("tracker update %d %v %v %v", tid, tx, ty, tz)
	}
	// Bob leaves and Alice's tracker drops his entity.
	_ = cb.Close()
	removed := false
	for i := 0; i < 60 && !removed; i++ {
		for _, id := range readRemove(t, pra, "alice drops bob") {
			if id == bobID {
				removed = true
			}
		}
	}
	if !removed {
		t.Fatalf("bob entity %d never removed", bobID)
	}
}

func containsStr(hay, needle string) bool {
	for i := 0; i+len(needle) <= len(hay); i++ {
		if hay[i:i+len(needle)] == needle {
			return true
		}
	}
	return false
}
