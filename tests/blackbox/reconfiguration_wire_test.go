package blackbox

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"syscall"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestServerReconfigurationRoundTripParity(t *testing.T) {
	t.Setenv("JAVA_TOOL_OPTIONS", os.Getenv("JAVA_TOOL_OPTIONS")+" -DMC_DEBUG_ENABLED=true -DMC_DEBUG_DEV_COMMANDS=true")
	const operatorName = "ConfigOperator"
	const targetName = "ConfigTarget"
	var host *server.Server
	tg := requireBlackboxFiles(t, nil, map[string]string{
		"ops.json": opsJSONFor(operatorName),
	}, func(s *server.Server) { host = s })
	defer tg.cleanup()

	for _, endpoint := range []struct {
		name, address string
		native        bool
	}{{"vanilla", tg.vanilla, true}, {"mc-go", tg.mcgo, false}} {
		t.Run(endpoint.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 55*time.Second)
			defer cancel()
			operator := openReconfigurationPeer(t, ctx, endpoint.address, operatorName)
			target := openReconfigurationPeer(t, ctx, endpoint.address, targetName)
			wantPosition := [3]float64{8.5, 72, -3.25}

			if err := operator.Command("tp ConfigTarget 8.5 72 -3.25 41 -17"); err != nil {
				t.Fatal(err)
			}
			waitReconfigurationPosition(t, ctx, target, wantPosition, 41, -17)
			if err := operator.Command("give ConfigTarget minecraft:diamond 3"); err != nil {
				t.Fatal(err)
			}
			waitReconfigurationReply(t, ctx, operator, "commands.give.success.single")

			startConfiguration := func() {
				if endpoint.native {
					if err := operator.Command("debugconfig config " + targetName); err != nil {
						t.Fatal(err)
					}
				} else if !host.ReconfigurePlayer(targetName) {
					t.Fatal("host did not start configuration")
				}
				start := waitReconfigurationPacket(t, ctx, target, server.IDPlayStartConfiguration)
				if len(start.Data) != 0 {
					t.Fatalf("Start Configuration body = %x", start.Data)
				}
			}
			waitForListDeparture := func() {
				t.Helper()
				if err := operator.Command("list"); err != nil {
					t.Fatal(err)
				}
				if p := waitReconfigurationReply(t, ctx, operator, "commands.list.players"); bytes.Contains(p.Data, []byte(targetName)) {
					t.Fatalf("temporarily configuring target is still in /list: %x", p.Data)
				}
			}
			startConfiguration()
			if !endpoint.native && host.ReconfigurePlayer(targetName) {
				t.Fatal("host accepted a second transition")
			}
			// Withhold the target's acknowledgement until a different player
			// has completed a command and seen the target leave the list.
			waitForListDeparture()
			resumeReconfiguredPlay(t, ctx, operator, target, endpoint.native)
			waitReconfigurationPosition(t, ctx, target, wantPosition, 41, -17)
			waitReconfigurationPacket(t, ctx, target, server.IDPlayChunkData)
			waitReconfigurationPacket(t, ctx, target, server.IDPlayChunkBatchDone)
			if err := target.SendPacket(server.IDPlayPlayerLoadedSB, nil); err != nil {
				t.Fatal(err)
			}

			if err := operator.Command("data get entity " + targetName + " Inventory"); err != nil {
				t.Fatal(err)
			}
			p := waitReconfigurationReply(t, ctx, operator, "commands.data.entity.query")
			if !bytes.Contains(p.Data, []byte("minecraft:diamond")) {
				t.Fatalf("target inventory lost the diamond stack: %x", p.Data)
			}
			if err := target.Command("list"); err != nil {
				t.Fatal(err)
			}
			if p := waitReconfigurationReply(t, ctx, target, "commands.list.players"); !bytes.Contains(p.Data, []byte(targetName)) {
				t.Fatalf("target did not return to /list: %x", p.Data)
			}

			startConfiguration()
			waitForListDeparture()
			if err := target.SendPacket(server.IDPlayConfigurationAcknowledgedSB, []byte{0}); err != nil {
				t.Fatal(err)
			}
			p, err := target.ReadPacket(ctx)
			if err != nil || p.ID != server.IDConfigDisconnect {
				t.Fatalf("malformed acknowledgement: expected Configuration Disconnect, got %#x (%x), %v", p.ID, p.Data, err)
			}
			body := bytes.NewReader(p.Data)
			raw, err := nbt.ReadUnnamed(body)
			reason, _ := raw.(map[string]any)
			if err != nil || body.Len() != 0 || reason["translate"] != "disconnect.genericReason" {
				t.Fatalf("malformed acknowledgement: invalid disconnect reason %#v, %v", raw, err)
			}
			if p, err := target.ReadPacket(ctx); !errors.Is(err, io.EOF) && !errors.Is(err, syscall.ECONNRESET) {
				t.Fatalf("malformed acknowledgement: expected socket closure, got %#x, %v", p.ID, err)
			}
		})
	}
}

func openReconfigurationPeer(t *testing.T, ctx context.Context, addr, name string) *conformance.PlayClient {
	t.Helper()
	peer, err := conformance.OpenPlay(ctx, conformance.Config{
		Endpoint: addr, Protocol: server.ProtocolVersion, Username: name, Timeout: 25 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = peer.Close() })
	return peer
}

func waitReconfigurationReply(t *testing.T, ctx context.Context, peer *conformance.PlayClient, key string) conformance.Packet {
	t.Helper()
	p, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool {
		return p.ID == server.IDPlayDisconnect || p.ID == server.IDPlaySystemChatCB && bytes.Contains(p.Data, []byte(key))
	})
	if err != nil || p.ID != server.IDPlaySystemChatCB {
		t.Fatalf("waiting for %s: packet %#x (%x), %v", key, p.ID, p.Data, err)
	}
	return p
}

func waitReconfigurationPacket(t *testing.T, ctx context.Context, peer *conformance.PlayClient, id int32) conformance.Packet {
	t.Helper()
	p, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool { return p.ID == id })
	if err != nil {
		t.Fatalf("waiting for packet %#x: %v", id, err)
	}
	return p
}

func waitReconfigurationPosition(t *testing.T, ctx context.Context, peer *conformance.PlayClient, want [3]float64, yaw, pitch float32) {
	t.Helper()
	waitObservedPlayPosition(t, ctx, peer, want, yaw, pitch, nil)
}

// A spawn or a removal can share the connection with the teleport.
// Let a pairing check see that traffic across the entire position wait.
func waitObservedPlayPosition(t *testing.T, ctx context.Context, peer *conformance.PlayClient, want [3]float64, yaw, pitch float32, observe func(conformance.Packet)) [3]float64 {
	t.Helper()
	p, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool {
		if observe != nil {
			observe(p)
		}
		if p.ID != server.IDPlaySyncPos {
			return false
		}
		r := protocol.NewPacketReader(p.Data)
		_, _ = r.VarInt()
		x, _ := r.Double()
		y, _ := r.Double()
		z, _ := r.Double()
		return [3]float64{x, y, z} == want
	})
	if err != nil {
		t.Fatalf("waiting for position %v: %v", want, err)
	}
	r := protocol.NewPacketReader(p.Data)
	_, _ = r.VarInt()
	if _, err := r.Read(24); err != nil {
		t.Fatal(err)
	}
	var motion [3]float64
	for i := range motion {
		v, err := r.Double()
		if err != nil {
			t.Fatal(err)
		}
		motion[i] = v
	}
	gotYaw, _ := r.Float()
	gotPitch, _ := r.Float()
	flags, err := r.Int()
	if err != nil || r.Remaining() != 0 || flags != 0 || gotYaw != yaw || gotPitch != pitch {
		t.Fatalf("position sync look = (%v, %v), flags = %#x, error %v", gotYaw, gotPitch, flags, err)
	}
	return motion
}

// resumeReconfiguredPlay finishes the phase transition and returns the
// new entity ID. Leave all post-login packets for the caller to inspect.
func resumeReconfiguredPlay(t *testing.T, ctx context.Context, operator, target *conformance.PlayClient, native bool) int32 {
	t.Helper()
	if err := target.SendPacket(server.IDPlayConfigurationAcknowledgedSB, nil); err != nil {
		t.Fatal(err)
	}

	if native {
		// A development command holds the official target in
		// Configuration. Its heartbeat proves the acknowledgement
		// switched listeners before the operator asks it to return.
		heartbeat := waitReconfigurationPacket(t, ctx, target, server.IDConfigKeepAliveCB)
		if len(heartbeat.Data) != 8 {
			t.Fatalf("configuration Keep Alive = %x", heartbeat.Data)
		}
		if err := target.SendPacket(server.IDConfigKeepAliveSB, heartbeat.Data); err != nil {
			t.Fatal(err)
		}
		id := server.OfflineUUID(target.Username())
		uuid := fmt.Sprintf("%x-%x-%x-%x-%x", id[:4], id[4:6], id[6:8], id[8:10], id[10:])
		if err := operator.Command("debugconfig unconfig " + uuid); err != nil {
			t.Fatal(err)
		}
	}
	finish, err := target.ReadPacket(ctx)
	if err != nil || finish.ID != server.IDConfigFinish || len(finish.Data) != 0 {
		t.Fatalf("expected empty Finish Configuration, got %#x (%x), %v", finish.ID, finish.Data, err)
	}
	if err := target.SendPacket(server.IDConfigFinishAck, nil); err != nil {
		t.Fatal(err)
	}
	join, err := target.ReadPacket(ctx)
	if err != nil || join.ID != server.IDPlayJoinGame || len(join.Data) < 4 {
		t.Fatalf("expected Play Login, got %#x (%x), %v", join.ID, join.Data, err)
	}
	entity := int32(binary.BigEndian.Uint32(join.Data[:4]))
	if entity == target.EntityID || entity == 0 {
		t.Fatalf("reconfiguration kept old entity %d or gave invalid entity %d", target.EntityID, entity)
	}

	return entity
}
