package blackbox

// TestEntityTrackingParity exercises vanilla's tracked-entity model
// (ChunkMap.TrackedEntity.updatePlayer): a player is paired with an
// entity while dx²+dz² <= min(viewDistance, clientTrackingRange)*16
// AND the entity's chunk is in the player's tracking view; leaving
// that window sends remove_entities, re-entering pairs again with the
// add_entity + set_entity_data + update_attributes pairing stream.
// Each leg asserts the pair/unpair/repair state, which is all that is
// stable: vanilla's sendChanges emit cadence races the read window, so
// the trailing move packet from a second sendChanges is timing luck —
// the assertions match on packet presence, never count or order.

import (
	"bytes"
	"net"
	"slices"
	"testing"
	"time"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// trackEvent records one packet that named the summoned entity — the
// leading varint of every entity-scoped clientbound packet is the
// entity id (remove_entities carries them after the count).
type trackEvent struct {
	id  byte
	ent int32
}

// trackRead collects entity packets naming entID for d. Keep-alives
// and chunk batches are answered so the window keeps streaming.
func trackRead(t *testing.T, tag string, c net.Conn, pr *protocol.Reader, pw *protocol.Writer, entID int32, d time.Duration) []trackEvent {
	t.Helper()
	var got []trackEvent
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		_ = c.SetReadDeadline(time.Now().Add(80 * time.Millisecond))
		for {
			p, err := pr.ReadPacket()
			if err != nil {
				break
			}
			switch p.ID {
			case server.IDPlayKeepAliveCB:
				_ = pw.WritePacket(server.IDPlayKeepAliveSB, p.Data)
			case server.IDPlayChunkBatchDone:
				_ = ackChunkBatch(pw)
			case server.IDPlaySyncPos:
				if id, err := protocol.NewPacketReader(p.Data).VarInt(); err == nil {
					var b protocol.Buffer
					b.VarInt(id)
					_ = pw.WritePacket(server.IDPlayTeleportConfirmSB, b.Bytes())
				}
			default:
				r := protocol.NewPacketReader(p.Data)
				if byte(p.ID) == 0x4d { // remove_entities: {count, ids[]}
					n, err := r.VarInt()
					if err != nil {
						break
					}
					for i := int32(0); i < n; i++ {
						id, err := r.VarInt()
						if err != nil {
							break
						}
						if id == entID {
							got = append(got, trackEvent{byte(p.ID), id})
						}
					}
					continue
				}
				id, err := r.VarInt()
				if err == nil && id == entID {
					got = append(got, trackEvent{byte(p.ID), id})
				}
			}
		}
	}
	return got
}

// trackHas reports whether any event of the given packet id was seen.
func trackHas(evs []trackEvent, ids ...byte) bool {
	for _, e := range evs {
		for _, id := range ids {
			if e.id == id {
				return true
			}
		}
	}
	return false
}

// The position-sync packet class: entity_position_sync plus the three
// move packets a delta emit picks instead.
var trackPosIds = []byte{0x23, 0x35, 0x36, 0x37}

func TestEntityTrackingParity(t *testing.T) {
	targets := requireBlackboxFiles(t, nil, map[string]string{
		"ops.json": opsJSONFor("Trk"),
	}, nil)
	defer targets.cleanup()

	run := func(tag, addr string) [][]trackEvent {
		c, pr, pw := joinPlayBlackbox(t, addr, "Trk")
		defer c.Close()
		if err := c.SetReadDeadline(time.Now().Add(60 * time.Second)); err != nil {
			t.Fatal(err)
		}
		waitForWirePacket(t, pr, server.IDPlayJoinGame)
		initial := awaitPlayReadyBlackbox(t, tag, c, pr, pw)
		home := func(p protocol.Packet) bool {
			if p.ID != server.IDPlayChunkData {
				return false
			}
			r := protocol.NewPacketReader(p.Data)
			x, xErr := r.Int()
			z, zErr := r.Int()
			return xErr == nil && zErr == nil && x == 0 && z == 0
		}
		if err := c.SetReadDeadline(time.Now().Add(15 * time.Second)); err != nil {
			t.Fatal(err)
		}
		peer := playSession{conn: c, pr: pr, pw: pw}
		// The armor stand is in column 0,0. Wait for the actual column
		// before summoning so a cold stream cannot hide the spawn.
		if !slices.ContainsFunc(initial, home) {
			readUntil(t, tag, peer, home)
		}
		// Keep the same entity available to the command selector during the
		// out-of-range leg, regardless of when the distant column loads.
		sendCommand(t, pw, "forceload add 140 140")
		readUntil(t, tag, peer, func(p protocol.Packet) bool {
			return p.ID == server.IDPlaySystemChatCB && chatKey(p.Data) == "commands.forceload.added.single"
		})
		ready := false
		for deadline := time.Now().Add(15 * time.Second); !ready && time.Now().Before(deadline); {
			if err := c.SetReadDeadline(deadline); err != nil {
				t.Fatal(err)
			}
			sendCommand(t, pw, "execute if loaded 140 -60 140")
			readUntil(t, tag, peer, func(p protocol.Packet) bool {
				if p.ID != server.IDPlaySystemChatCB {
					return false
				}
				ready = chatKey(p.Data) == "commands.execute.conditional.pass"
				return ready || bytes.Contains(p.Data, []byte("commands.execute.conditional.fail"))
			})
			if !ready {
				time.Sleep(50 * time.Millisecond)
			}
		}
		if !ready {
			t.Fatalf("%s distant armor stand column never became ready", tag)
		}
		sendCommand(t, pw, "summon minecraft:armor_stand 8.5 -60 8.5 {Marker:1b,NoGravity:1b}")
		if err := c.SetReadDeadline(time.Now().Add(15 * time.Second)); err != nil {
			t.Fatal(err)
		}
		var entID int32
		readUntil(t, tag, peer, func(p protocol.Packet) bool {
			if p.ID != server.IDPlaySpawnEntity {
				return false
			}
			r := protocol.NewPacketReader(p.Data)
			id, idErr := r.VarInt()
			_, uuidErr := r.UUID()
			ty, tyErr := r.VarInt()
			name, known := server.EntityTypeName(ty)
			if idErr != nil || uuidErr != nil || tyErr != nil || !known || name != "armor_stand" {
				return false
			}
			entID = id
			return true
		})
		// Drain leftover burst so each leg starts quiet.
		trackRead(t, tag, c, pr, pw, entID, 300*time.Millisecond)

		var legs [][]trackEvent
		for leg, dest := range []string{
			"10.5 -60 10.5",   // same chunk — position sync, stays paired
			"25.5 -60 25.5",   // a chunk over — still inside range+view
			"140.5 -60 140.5", // in the 8-chunk view but past 128 blocks
			"8.5 -60 8.5",     // home again — re-pairs with a fresh add
		} {
			sendCommand(t, pw, "tp @e[type=minecraft:armor_stand,limit=1] "+dest)
			events := trackRead(t, tag, c, pr, pw, entID, 1800*time.Millisecond)
			if leg == 3 {
				for deadline := time.Now().Add(8 * time.Second); !trackHas(events, 0x01) && time.Now().Before(deadline); {
					events = append(events, trackRead(t, tag, c, pr, pw, entID, 300*time.Millisecond)...)
				}
			}
			legs = append(legs, events)
		}
		return legs
	}

	vLegs := run("vanilla", targets.vanilla)
	mLegs := run("mc-go", targets.mcgo)

	// The deterministic leg: 2 blocks in the same chunk always emits
	// the position packet and never unpairs.
	if !trackHas(vLegs[0], trackPosIds...) {
		t.Errorf("same-chunk leg: vanilla sent no position packet (%v)", vLegs[0])
	}
	if !trackHas(mLegs[0], trackPosIds...) {
		t.Errorf("same-chunk leg: mc-go sent no position packet (%v)", mLegs[0])
	}
	if trackHas(vLegs[0], 0x4d) || trackHas(mLegs[0], 0x4d) {
		t.Errorf("same-chunk leg: unexpected unpair (vanilla %v, mc-go %v)", vLegs[0], mLegs[0])
	}
	// The out-of-range leg unpairs for sure — on vanilla it may fire
	// one leg early when the chunk-pending race loses, so assert on
	// legs 1+2 together.
	if !trackHas(vLegs[1], 0x4d) && !trackHas(vLegs[2], 0x4d) {
		t.Errorf("out-of-range: vanilla sent no remove_entities (%v | %v)", vLegs[1], vLegs[2])
	}
	if !trackHas(mLegs[1], 0x4d) && !trackHas(mLegs[2], 0x4d) {
		t.Errorf("out-of-range: mc-go sent no remove_entities (%v | %v)", mLegs[1], mLegs[2])
	}
	// The return leg re-pairs — a fresh add_entity on both.
	if !trackHas(vLegs[3], 0x01) {
		t.Errorf("back leg: vanilla sent no add_entity (%v)", vLegs[3])
	}
	if !trackHas(mLegs[3], 0x01) {
		t.Errorf("back leg: mc-go sent no add_entity (%v)", mLegs[3])
	}
	for i := range vLegs {
		t.Logf("leg%d: vanilla=%v mc-go=%v", i, vLegs[i], mLegs[i])
	}
}
