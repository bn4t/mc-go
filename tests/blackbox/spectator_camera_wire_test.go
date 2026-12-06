package blackbox

import (
	"bytes"
	"context"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestSpectatorCameraLifecycleWireParity(t *testing.T) {
	const name = "WireCam"
	targets := requireBlackboxFiles(t, map[string]string{"view-distance": "3", "simulation-distance": "3"},
		map[string]string{"ops.json": opsJSONFor(name)}, nil)
	defer targets.cleanup()
	cameraID := server.LatestVersion().IDs.PlaySetCamera
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			peer := openChatTestPeer(t, target.addr, name)
			capturePlayCommand(t, peer, "tp @s 0.5 -60 0.5 -15 10", server.IDPlaySyncPos)
			capturePlayCommand(t, peer, "gamemode spectator")
			if err := peer.Command(`summon pig 5.5 -60 1.5 {NoAI:1b,NoGravity:1b,Tags:["WireCamTarget"]}`); err != nil {
				t.Fatal(err)
			}
			wait := func(match func(conformance.Packet) bool) conformance.Packet {
				t.Helper()
				ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
				defer cancel()
				p, err := peer.WaitPacket(ctx, match)
				if err != nil {
					t.Fatal(err)
				}
				return p
			}
			kind, _ := server.EntityTypeID("pig")
			var pig int32
			wait(func(p conformance.Packet) bool {
				if p.ID != server.IDPlaySpawnEntity {
					return false
				}
				r := protocol.NewPacketReader(p.Data)
				id, _ := r.VarInt()
				_, _ = r.UUID()
				got, err := r.VarInt()
				if err != nil || got != kind {
					return false
				}
				pig = id
				return true
			})
			capturePlayCommand(t, peer, "tp @e[tag=WireCamTarget,limit=1] 5.5 -60 1.5 94 23")
			selectCamera := func(id int32) {
				t.Helper()
				var request protocol.Buffer
				request.VarInt(id)
				sendChatWirePacket(t, peer, server.IDPlaySpectatorActionSB, request.Bytes())
			}
			nextCameraPacket := func() conformance.Packet {
				return wait(func(p conformance.Packet) bool { return p.ID == server.IDPlaySyncPos || p.ID == cameraID })
			}
			assertCamera := func(id int32, x, z float64, yaw, pitch float32) {
				t.Helper()
				position := nextCameraPacket()
				r := protocol.NewPacketReader(position.Data)
				_, sequenceErr := r.VarInt()
				got, _ := r.Read(r.Remaining())
				var want protocol.Buffer
				want.Double(x)
				want.Double(-60)
				want.Double(z)
				for range 3 {
					want.Double(0)
				}
				want.Float(yaw)
				want.Float(pitch)
				want.Int(0)
				if position.ID != server.IDPlaySyncPos || sequenceErr != nil || !bytes.Equal(got, want.Bytes()) {
					t.Fatalf("camera %d position packet %#x with body %x, want %#x and %x after sequence",
						id, position.ID, position.Data, server.IDPlaySyncPos, want.Bytes())
				}
				camera := nextCameraPacket()
				var entity protocol.Buffer
				entity.VarInt(id)
				if camera.ID != cameraID || !bytes.Equal(camera.Data, entity.Bytes()) {
					t.Fatalf("camera packet %#x body %x, want %#x and %x", camera.ID, camera.Data, cameraID, entity.Bytes())
				}
			}
			selectCamera(pig + 1)
			assertCamera(pig, 5.5, 1.5, -15, 10)
			for _, selection := range []int32{pig + 1, 0} {
				selectCamera(selection)
				for _, packet := range capturePlayCommand(t, peer, `tellraw @s "camera barrier"`, cameraID, server.IDPlaySyncPos) {
					if packet.ID == cameraID || packet.ID == server.IDPlaySyncPos {
						t.Fatalf("selection %d sent an extra camera or position packet", selection)
					}
				}
			}

			capturePlayCommand(t, peer, "tp @e[tag=WireCamTarget,limit=1] 10.5 -60 3.5 114 -13")
			deadline := time.Now().Add(8 * time.Second)
			followed := false
			for !followed && time.Now().Before(deadline) {
				for _, packet := range capturePlayCommand(t, peer,
					`execute positioned 10.5 -60 3.5 if entity @s[distance=..0.01] run tellraw @s "camera followed"`, cameraID, server.IDPlaySyncPos) {
					if packet.ID == cameraID || packet.ID == server.IDPlaySyncPos {
						t.Fatal("following the attached target resent the camera or teleported the viewer")
					}
					text, _ := nbt.ReadUnnamed(bytes.NewReader(packet.Data))
					if text == "camera followed" {
						followed = true
					}
				}
				if !followed {
					time.Sleep(50 * time.Millisecond)
				}
			}
			if !followed {
				t.Fatal("spectator's position did not follow the camera target")
			}
			sendChatWirePacket(t, peer, server.IDPlayPlayerInputSB, []byte{0x20})
			assertCamera(peer.EntityID, 10.5, 3.5, 114, -13)
			sendChatWirePacket(t, peer, server.IDPlayPlayerInputSB, []byte{0})
			selectCamera(pig + 1)
			assertCamera(pig, 10.5, 3.5, 114, -13)
			if err := peer.Command("spectate"); err != nil {
				t.Fatal(err)
			}
			assertCamera(peer.EntityID, 10.5, 3.5, 114, -13)
			wait(func(p conformance.Packet) bool {
				return p.ID == server.IDPlaySystemChatCB && chatKey(p.Data) == "commands.spectate.success.stopped"
			})
			selectCamera(pig + 1)
			assertCamera(pig, 10.5, 3.5, 114, -13)
			if err := peer.Command("kill @e[tag=WireCamTarget,limit=1]"); err != nil {
				t.Fatal(err)
			}
			assertCamera(peer.EntityID, 10.5, 3.5, 114, -13)
		})
	}
}
