package blackbox

import (
	"bytes"
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// TestSpectatorTeleportEntityParity measures UUID-targeted spectator travel,
// including mob targets, target orientation, and the non-spectator gate.
// Oracle: official 26.2 server SHA-1 823e2250d24b3ddac457a60c92a6a941943fcd6a;
// wire observation plus JDK 25 javap measurement of
// ServerGamePacketListenerImpl.handleTeleportToEntityPacket.
func TestSpectatorTeleportEntityParity(t *testing.T) {
	targets := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor("P")}, nil)
	defer targets.cleanup()
	run := func(addr string) [][]float64 {
		c, pr, pw := joinPlayBlackbox(t, addr, "P")
		defer c.Close()
		_ = c.SetDeadline(time.Time{})
		_ = pw.WritePacket(server.IDPlayPlayerLoadedSB, nil)
		sink := newChatSinkTP(pr, pw)
		command := func(cmd string) {
			sendCommand(t, pw, cmd)
			sendCommand(t, pw, "say SPECTATOR_BARRIER")
			deadline := time.Now().Add(45 * time.Second)
			for time.Now().Before(deadline) {
				for _, line := range sink.take() {
					if strings.Contains(line, "SPECTATOR_BARRIER") {
						return
					}
				}
				time.Sleep(30 * time.Millisecond)
			}
			t.Fatalf("command did not complete: %s", cmd)
		}
		command("tick freeze")
		command("tp @s 0.5 70.5 0.5 0 0")
		command("summon minecraft:pig 12.5 70.5 15.5 {NoAI:1b,NoGravity:1b,UUID:[I;0,0,0,12345],Rotation:[75f,20f]}")
		teleport := func(id byte) {
			var b protocol.Buffer
			var uuid [16]byte
			uuid[14], uuid[15] = 48, id
			b.UUID(uuid)
			_ = pw.WritePacket(server.IDPlayTeleportToEntitySB, b.Bytes())
			time.Sleep(350 * time.Millisecond)
		}
		sample := func() []float64 {
			pos := dataGetFloats(t, sink, pw, "@s", "Pos")
			_, yaw := dataGetSel(t, sink, pw, "@s", "Rotation[0]")
			_, pitch := dataGetSel(t, sink, pw, "@s", "Rotation[1]")
			return append(pos, yaw, pitch)
		}
		teleport(57)
		out := [][]float64{sample()}
		command("gamemode spectator")
		teleport(57)
		out = append(out, sample())
		teleport(58)
		out = append(out, sample())
		// A player target also verifies UUID resolution across dimensions.
		q, qpr, qpw := joinPlayBlackbox(t, addr, "Q")
		defer q.Close()
		_ = q.SetDeadline(time.Time{})
		_ = qpw.WritePacket(server.IDPlayPlayerLoadedSB, nil)
		newChatSinkTP(qpr, qpw)
		command("execute in minecraft:the_nether run tp Q 8.5 70.5 8.5")
		command("rotate Q 110 35")
		sink.take()
		var target protocol.Buffer
		target.UUID(offlineUUIDBlackbox("Q"))
		_ = pw.WritePacket(server.IDPlayTeleportToEntitySB, target.Bytes())
		respawn := false
		deadline := time.Now().Add(30 * time.Second)
		for !respawn && time.Now().Before(deadline) {
			for _, line := range sink.take() {
				if strings.HasPrefix(line, fmt.Sprintf("%#x:", server.IDPlayRespawn)) {
					respawn = true
				}
			}
			if !respawn {
				time.Sleep(30 * time.Millisecond)
			}
		}
		if !respawn {
			t.Fatalf("%s cross-dimension spectator teleport omitted Respawn", addr)
		}
		out = append(out, sample())
		return out
	}
	want := run(targets.vanilla)
	t.Logf("vanilla: %v", want)
	got := run(targets.mcgo)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("vanilla %v; mc-go %v", want, got)
	}
	if !reflect.DeepEqual(want[3], []float64{8.5, 70.5, 8.5, 110, 35}) {
		t.Fatalf("oracle cross-dimension teleport failed: %v", want)
	}
	if !reflect.DeepEqual(want[1], []float64{12.5, 70.5, 15.5, 75, 20}) {
		t.Fatalf("oracle did not teleport: %v", want)
	}
}

func TestSpectatorTeleportTargetAdmissionWireParity(t *testing.T) {
	const name, targetName = "SpectatorWire", "TargetLoading"
	targets := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor(name)}, nil)
	defer targets.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			peer := openChatTestPeer(t, host.addr, name)
			capturePlayCommand(t, peer, "tp @s 1.5 -60 0.5 0 0", server.IDPlaySyncPos)
			capturePlayCommand(t, peer, "gamemode spectator")
			conn, reader, writer := loginStart(t, host.addr, targetName)
			defer conn.Close()
			readLoginSuccess(t, reader, writer, host.name)
			if err := writer.WritePacket(server.IDLoginAcknowledged, nil); err != nil {
				t.Fatal(err)
			}
			scanConfigForKnownPacks(t, host.name, reader)
			var request protocol.Buffer
			request.UUID(server.OfflineUUID(targetName))
			sendChatWirePacket(t, peer, server.IDPlayTeleportToEntitySB, request.Bytes())
			for _, p := range capturePlayCommand(t, peer, "version", server.IDPlayRespawn, server.IDPlaySyncPos) {
				if p.ID == server.IDPlayRespawn || p.ID == server.IDPlaySyncPos {
					t.Fatalf("a target in Configuration triggered teleport packet %#x, body %x", p.ID, p.Data)
				}
			}
			sendKnownPacks(t, writer, "26.2")
			receiveFinishConfiguration(t, reader)
			if err := writer.WritePacket(server.IDConfigFinishAck, nil); err != nil {
				t.Fatal(err)
			}
			awaitPlayReadyBlackbox(t, targetName, conn, reader, writer)
			capturePlayCommand(t, peer, "tp "+targetName+" 7.5 -60 2.5 45 12")
			wait := func(match func(conformance.Packet) bool) conformance.Packet {
				t.Helper()
				ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
				defer cancel()
				p, err := peer.WaitPacket(ctx, match)
				if err != nil {
					t.Fatalf("waiting for spectator travel: %v", err)
				}
				return p
			}
			checkPosition := func(p conformance.Packet, x, z float64, yaw, pitch float32) {
				t.Helper()
				r := protocol.NewPacketReader(p.Data)
				_, seqErr := r.VarInt()
				position, _ := r.Read(r.Remaining())
				var want protocol.Buffer
				for _, coordinate := range []float64{x, -60, z, 0, 0, 0} {
					want.Double(coordinate)
				}
				want.Float(yaw)
				want.Float(pitch)
				want.Int(0)
				if p.ID != server.IDPlaySyncPos || seqErr != nil || !bytes.Equal(position, want.Bytes()) {
					t.Fatalf("spectator packet %#x body %x, want position %x after sequence", p.ID, p.Data, want.Bytes())
				}
			}
			sendChatWirePacket(t, peer, server.IDPlayTeleportToEntitySB, request.Bytes())
			checkPosition(wait(func(p conformance.Packet) bool { return p.ID == server.IDPlaySyncPos }), 7.5, 2.5, 45, 12)
			capturePlayCommand(t, peer, "tp @s 7.5 -60 2.5 0 0", server.IDPlaySyncPos)
			if err := peer.Command("summon pig 5.5 -60 0.5 {NoAI:1b,NoGravity:1b}"); err != nil {
				t.Fatal(err)
			}
			var pig int32
			pigType, _ := server.EntityTypeID("pig")
			wait(func(p conformance.Packet) bool {
				if p.ID != server.IDPlaySpawnEntity {
					return false
				}
				r := protocol.NewPacketReader(p.Data)
				id, _ := r.VarInt()
				_, _ = r.UUID()
				kind, err := r.VarInt()
				if err != nil || kind != pigType {
					return false
				}
				pig = id
				return true
			})
			cameraID := server.LatestVersion().IDs.PlaySetCamera
			cameraOrPosition := func(p conformance.Packet) bool { return p.ID == cameraID || p.ID == server.IDPlaySyncPos }
			checkCamera := func(p conformance.Packet, id int32) {
				t.Helper()
				var want protocol.Buffer
				want.VarInt(id)
				if p.ID != cameraID || !bytes.Equal(p.Data, want.Bytes()) {
					t.Fatalf("spectator camera packet %#x body %x, want %#x body %x", p.ID, p.Data, cameraID, want.Bytes())
				}
			}
			var selectPig protocol.Buffer
			selectPig.VarInt(pig + 1)
			sendChatWirePacket(t, peer, server.IDPlaySpectatorActionSB, selectPig.Bytes())
			checkPosition(wait(cameraOrPosition), 5.5, .5, 0, 0)
			checkCamera(wait(cameraOrPosition), pig)
			sendChatWirePacket(t, peer, server.IDPlayTeleportToEntitySB, request.Bytes())
			checkPosition(wait(cameraOrPosition), 5.5, .5, 0, 0)
			checkCamera(wait(cameraOrPosition), peer.EntityID)
			checkPosition(wait(cameraOrPosition), 7.5, 2.5, 45, 12)
		})
	}
}
