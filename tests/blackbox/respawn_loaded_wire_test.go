package blackbox

import (
	"bytes"
	"context"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestPlayerLoadedAfterRespawnWireParity(t *testing.T) {
	testPlayerLoadAfterRespawn(t, false)
}

func TestPlayerLoadFrozenGraceWireParity(t *testing.T) {
	testPlayerLoadAfterRespawn(t, true)
}

// Command feedback alone does not establish the initial gameplay state.
// Confirm a gameplay query on the same connection and two player frames
// before killing the original body. The replacement still withholds Loaded.
func openRespawnInputPeer(t *testing.T, addr, name string) *conformance.PlayClient {
	t.Helper()
	peer := openChatTestPeer(t, addr, name)
	capturePlayCommand(t, peer, "spawnpoint @s 8 -60 3 180 0")
	capturePlayCommand(t, peer, "scoreboard objectives add ready minecraft.custom:minecraft.play_time")
	capturePlayCommand(t, peer, "scoreboard objectives setdisplay sidebar ready")
	var q protocol.Buffer
	q.VarInt(1)
	q.VarInt(peer.EntityID)
	sendChatWirePacket(t, peer, server.IDPlayEntityTagQuerySB, q.Bytes())
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	p, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool { return p.ID == server.IDPlayTagQueryCB })
	if err != nil {
		t.Fatal(err)
	}
	r := bytes.NewReader(p.Data)
	tx, x := protocol.ReadVarInt(r)
	raw, y := nbt.ReadUnnamed(r)
	tag, ok := raw.(map[string]any)
	if x != nil || y != nil || tx != 1 || r.Len() != 0 || !ok || tag["Health"] != float32(20) {
		t.Fatalf("initial body query %d health %v errors %v/%v", tx, tag["Health"], x, y)
	}
	var first int32
	_, err = peer.WaitPacket(ctx, func(p conformance.Packet) bool {
		if p.ID != server.IDPlayUpdateScore {
			return false
		}
		r := protocol.NewPacketReader(p.Data)
		who, a := r.String()
		objective, b := r.String()
		frame, c := r.VarInt()
		if a != nil || b != nil || c != nil {
			t.Fatal("invalid initial player score")
		}
		if who != name || objective != "ready" {
			return false
		}
		if first == 0 {
			first = frame
		}
		return frame >= first+2
	})
	if err != nil {
		t.Fatalf("initial player clock from %d: %v", first, err)
	}
	capturePlayCommand(t, peer, "scoreboard objectives remove ready")
	return peer
}

func TestPlayerInputAfterRespawnWireParity(t *testing.T) {
	const name = "LoadedInput"
	targets := requireBlackboxFiles(t, map[string]string{"view-distance": "3", "simulation-distance": "3"},
		map[string]string{"ops.json": opsJSONFor(name)}, nil)
	defer targets.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			peer := openRespawnInputPeer(t, target.addr, name)
			if err := peer.Command("kill @s"); err != nil {
				t.Fatal(err)
			}
			wait := func(id int32) {
				t.Helper()
				ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
				defer cancel()
				if _, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool { return p.ID == id }); err != nil {
					t.Fatalf("wait for packet %#x: %v", id, err)
				}
			}
			wait(server.IDPlayCombatDeath)
			sendChatWirePacket(t, peer, server.IDPlayClientStatusSB, []byte{0})
			wait(server.IDPlayRespawn)
			wait(server.IDPlaySyncPos)
			sendChatWirePacket(t, peer, server.IDPlayPlayerInputSB, []byte{0x20})
			// The watcher fires after the packet handler, on the player tick.
			// Leave several ticks before the command receipt while still inside
			// the 60-tick terrain loading grace period.
			time.Sleep(250 * time.Millisecond)
			for _, p := range capturePlayCommand(t, peer, "version", server.IDPlayEntityMetadata) {
				if p.ID != server.IDPlayEntityMetadata {
					continue
				}
				r := protocol.NewPacketReader(p.Data)
				if id, err := r.VarInt(); err != nil || id != peer.EntityID {
					continue
				}
				for {
					index, err := r.Byte()
					if err != nil || index > 6 {
						break
					}
					typ, err := r.VarInt()
					value, ok := readMetaValue(r, int(typ))
					if err != nil || !ok {
						t.Fatalf("invalid player metadata %x", p.Data)
					}
					if (index == 6 && typ == 20 && value == 5) || (index == 0 && typ == 0 && value&2 != 0) {
						t.Fatalf("shift changed player metadata before Player Loaded: %x", p.Data)
					}
				}
			}
			sendChatWirePacket(t, peer, server.IDPlayPlayerLoadedSB, nil)
			sendChatWirePacket(t, peer, server.IDPlayPlayerInputSB, []byte{0x20})
			waitPose(t, peer, peer.EntityID, 0, 5)
			sendChatWirePacket(t, peer, server.IDPlayPlayerInputSB, []byte{0})
			waitPose(t, peer, peer.EntityID, 5, 0)
		})
	}
}

func TestPlayerCommandSprintAfterRespawnWireParity(t *testing.T) {
	const name = "LoadedSprint"
	targets := requireBlackboxFiles(t, map[string]string{"view-distance": "3", "simulation-distance": "3"},
		map[string]string{"ops.json": opsJSONFor(name)}, nil)
	defer targets.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			peer := openRespawnInputPeer(t, target.addr, name)
			if err := peer.Command("kill @s"); err != nil {
				t.Fatal(err)
			}
			wait := func(id int32) {
				t.Helper()
				ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
				defer cancel()
				if _, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool { return p.ID == id }); err != nil {
					t.Fatalf("wait for packet %#x: %v", id, err)
				}
			}
			wait(server.IDPlayCombatDeath)
			sendChatWirePacket(t, peer, server.IDPlayClientStatusSB, []byte{0})
			wait(server.IDPlayRespawn)
			wait(server.IDPlaySyncPos)
			clock := &combatClock{t: t, peer: peer}
			sprint := func(action int32) []byte {
				var b protocol.Buffer
				b.VarInt(peer.EntityID + 10)
				b.VarInt(action)
				b.VarInt(-1)
				sendChatWirePacket(t, peer, server.IDPlayPlayerCommandSB, b.Bytes())
				var flags []byte
				clock.observe = func(p conformance.Packet) {
					if p.ID != server.IDPlayEntityMetadata {
						return
					}
					r := protocol.NewPacketReader(p.Data)
					id, err := r.VarInt()
					index, indexErr := r.Byte()
					if err != nil || indexErr != nil || id != peer.EntityID || index != 0 {
						return
					}
					serializer, serErr := r.VarInt()
					flag, flagErr := r.Byte()
					if serErr != nil || flagErr != nil || serializer != 0 {
						t.Fatalf("invalid shared flags in %x", p.Data)
					}
					flags = append(flags, flag)
				}
				// Keep the world running across the unloaded and loaded commands.
				// Both the no-op and the exact metadata cases need a witnessed
				// tracker pass before the next action can start.
				target := clock.now() + 6
				deadline := time.Now().Add(10 * time.Second)
				for clock.now() < target {
					if time.Now().After(deadline) {
						t.Fatalf("sprint %d did not reach world tick %d", action, target)
					}
				}
				clock.observe = nil
				return flags
			}
			for _, b := range sprint(1) {
				if b&0x08 != 0 {
					t.Errorf("sprint before Player Loaded produced flags %#x", b)
				}
			}
			sendChatWirePacket(t, peer, server.IDPlayPlayerLoadedSB, nil)
			for _, tc := range []struct {
				name   string
				action int32
				want   []byte
			}{
				{"start", 1, []byte{0x08}}, {"start replay", 1, nil},
				{"stop", 2, []byte{0}}, {"stop replay", 2, nil},
			} {
				if got := sprint(tc.action); !slices.Equal(got, tc.want) {
					t.Errorf("%s shared flags %x, want %x", tc.name, got, tc.want)
				}
			}
		})
	}
}

func testPlayerLoadAfterRespawn(t *testing.T, frozen bool) {
	t.Helper()
	const name = "LoadedRespawn"
	tg := requireBlackboxFiles(t, map[string]string{"view-distance": "3", "simulation-distance": "3"}, map[string]string{"ops.json": opsJSONFor(name)}, nil)
	defer tg.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			peer := openChatTestPeer(t, target.addr, name)
			capturePlayCommand(t, peer, "setblock 8 -60 0 minecraft:oak_sign[rotation=0]")
			capturePlayCommand(t, peer, "spawnpoint @s 8 -60 3 180 0")
			if frozen {
				capturePlayCommand(t, peer, "tick freeze")
			}
			if err := peer.Command("kill @s"); err != nil {
				t.Fatal(err)
			}
			wait := func(id int32) conformance.Packet {
				t.Helper()
				ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
				defer cancel()
				p, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool { return p.ID == id })
				if err != nil {
					t.Fatalf("wait for %#x: %v", id, err)
				}
				return p
			}
			wait(server.IDPlayCombatDeath)
			sendChatWirePacket(t, peer, server.IDPlayClientStatusSB, []byte{0})
			wait(server.IDPlayRespawn)
			wait(server.IDPlaySyncPos)
			useSign := func(sequence int32) {
				t.Helper()
				var use protocol.Buffer
				use.VarInt(0)
				use.Position(8, -60, 0)
				use.VarInt(3)
				use.Float(0.5)
				use.Float(1)
				use.Float(0.5)
				use.Bool(false)
				use.Bool(false)
				use.VarInt(sequence)
				sendChatWirePacket(t, peer, server.IDPlayUseItemOnSB, use.Bytes())
			}
			useSign(1)
			for _, p := range capturePlayCommand(t, peer, `tellraw @s "respawn gate barrier"`, server.IDPlayOpenSignEditor) {
				if p.ID == server.IDPlayOpenSignEditor {
					t.Fatal("opened the editor before the new Player Loaded")
				}
			}
			if frozen {
				var frozenAge int64
				// Four updates span at least 60 server ticks at the
				// once-per-20-tick cadence even when world age is fixed.
				for i := 0; i < 4; i++ {
					packet := wait(server.IDPlayUpdateTime)
					age, err := protocol.NewPacketReader(packet.Data).Long()
					if err != nil || (i > 0 && age != frozenAge) {
						t.Fatalf("frozen world age %d, previous %d: %v", age, frozenAge, err)
					}
					frozenAge = age
				}
			} else {
				sendChatWirePacket(t, peer, server.IDPlayPlayerLoadedSB, nil)
			}
			useSign(2)
			p := wait(server.IDPlayOpenSignEditor)
			r := protocol.NewPacketReader(p.Data)
			x, y, z, err := r.Position()
			if err != nil || x != 8 || y != -60 || z != 0 {
				t.Fatalf("unexpected sign editor %x: %v", p.Data, err)
			}
			if _, err := r.Bool(); err != nil || r.Remaining() != 0 {
				t.Fatalf("invalid sign editor body %x: %v", p.Data, err)
			}

		})
	}
}
