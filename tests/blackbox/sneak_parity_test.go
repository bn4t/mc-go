package blackbox

import (
	"context"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// readMetaValue reads one metadata value for the supported primitive
// types, returning the numeric value for VarInt-like types.
func readMetaValue(r *protocol.PacketReader, typ int) (int32, bool) {
	switch typ {
	case 0: // Byte
		v, err := r.Byte()
		return int32(v), err == nil
	case 1: // VarInt
		v, err := r.VarInt()
		return v, err == nil
	case 3: // Float
		_, err := r.Float()
		return 0, err == nil
	case 7: // Slot
		count, err := r.VarInt()
		if err != nil {
			return 0, false
		}
		if count <= 0 {
			return 0, true
		}
		if _, err := r.VarInt(); err != nil {
			return 0, false
		}
		if _, err := r.VarInt(); err != nil {
			return 0, false
		}
		if _, err := r.VarInt(); err != nil {
			return 0, false
		}
		return 0, true
	case 8: // Boolean
		_, err := r.Bool()
		return 0, err == nil
	case 19: // Optional VarInt
		v, err := r.VarInt()
		return v, err == nil
	case 20: // Pose
		v, err := r.VarInt()
		return v, err == nil
	default:
		return 0, false
	}
}

// waitPose reads through entity tracking snapshots and requires the new pose.
func waitPose(t *testing.T, peer *conformance.PlayClient, eid, previous, expected int32) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	for {
		p, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool { return p.ID == server.IDPlayEntityMetadata })
		if err != nil {
			t.Fatalf("%s waiting for entity %d pose %d: %v", peer.Username(), eid, expected, err)
		}
		r := protocol.NewPacketReader(p.Data)
		got, err := r.VarInt()
		if err != nil || got != eid {
			continue
		}
		for {
			index, err := r.Byte()
			if err != nil {
				t.Fatalf("metadata index: %v", err)
			}
			if index == 0xFF {
				break
			}
			typ, err := r.VarInt()
			if err != nil {
				t.Fatalf("metadata type: %v", err)
			}
			val, ok := readMetaValue(r, int(typ))
			if !ok {
				t.Fatalf("unsupported metadata type %d", typ)
			}
			if typ == 20 {
				if index != 6 {
					t.Fatalf("pose metadata index = %d, want 6 (base Entity pose)", index)
				}
				switch val {
				case expected:
					return
				case previous:
					t.Logf("%s saw another snapshot of pose %d before %d", peer.Username(), previous, expected)
				default:
					t.Fatalf("%s saw pose %d, want transition from %d to %d", peer.Username(), val, previous, expected)
				}
			}
		}
	}
}

// TestSneakPosePackets proves the sneak pose metadata at the packet
// level: Player Input with the sneak bit makes both the subject and
// observers receive Set Entity Data with the pose entry (index 6,
// type 20, SNEAKING=5), and clearing the bit restores STANDING=0.
func TestSneakPosePackets(t *testing.T) {
	addr := requireMcGoOnly(t)
	alice := openChatTestPeer(t, addr, "SneakAlice")
	bob := openChatTestPeer(t, addr, "SneakBob")
	// OpenPlay has acknowledged the opening teleport and chunk batch.
	if err := bob.SendPacket(server.IDPlayMoveStatusSB, []byte{1}); err != nil {
		t.Fatal(err)
	}
	wantUUID := offlineUUIDBlackbox("SneakAlice")
	tracksAlice := func(p conformance.Packet) bool {
		if p.ID != server.IDPlaySpawnEntity {
			return false
		}
		r := protocol.NewPacketReader(p.Data)
		id, idErr := r.VarInt()
		uuid, uuidErr := r.UUID()
		return idErr == nil && uuidErr == nil && id == alice.EntityID && uuid == wantUUID
	}
	found := false
	for _, p := range bob.InitialPackets() {
		if tracksAlice(p) {
			found = true
			break
		}
	}
	if !found {
		ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
		defer cancel()
		if _, err := bob.WaitPacket(ctx, tracksAlice); err != nil {
			t.Fatalf("waiting for Alice to enter Bob's tracker: %v", err)
		}
	}

	sendChatWirePacket(t, alice, server.IDPlayPlayerInputSB, []byte{0x20})
	waitPose(t, bob, alice.EntityID, 0, 5)
	waitPose(t, alice, alice.EntityID, 0, 5)

	sendChatWirePacket(t, alice, server.IDPlayPlayerInputSB, []byte{0})
	waitPose(t, bob, alice.EntityID, 5, 0)
	waitPose(t, alice, alice.EntityID, 5, 0)
}
