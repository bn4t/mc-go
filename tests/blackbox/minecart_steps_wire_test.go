package blackbox

import (
	"bytes"
	"context"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestExperimentalMinecartStepsWireParity(t *testing.T) {
	const op = "MinecartProbe"
	targets := requireBlackboxFiles(t, map[string]string{
		"initial-enabled-packs": "vanilla,minecart_improvements",
		"view-distance":         "2",
		"simulation-distance":   "2",
	}, map[string]string{"ops.json": opsJSONFor(op)}, func(s *server.Server) {
		s.MinecartImprovements = true
		s.ViewDistance = 2
		s.SimulationDistance = 2
		s.SetOpLevel(op, 4)
	})
	defer targets.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			peer := openChatTestPeer(t, target.addr, op)
			if target.name == "vanilla" {
				assertExperimentalMinecartSteps(t, peer)
				return
			}
			ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
			defer cancel()
			legacy, err := conformance.OpenPlay(ctx, conformance.Config{
				Endpoint: target.addr, Protocol: 775, Version: "26.1", Username: "LegacyCart", Timeout: 25 * time.Second,
			})
			if err != nil {
				t.Fatal(err)
			}
			defer legacy.Close()
			assertMinecartFeatures(t, legacy, false)
			capturePlayCommand(t, peer, "tp LegacyCart 3.5 -60 5.5")
			v, _ := server.NegotiateVersion(775)
			if _, err := legacy.WaitPacket(ctx, func(p conformance.Packet) bool { return p.ID == v.IDs.PlaySyncPos }); err != nil {
				t.Fatalf("waiting for 775 viewer teleport: %v", err)
			}
			cartID := assertExperimentalMinecartSteps(t, peer)
			_, err = legacy.WaitPacket(ctx, func(p conformance.Packet) bool {
				switch p.ID {
				case v.IDs.PlayMoveEntityPos, v.IDs.PlayMoveEntityPosRot, v.IDs.PlayEntityTeleportCB:
					id, err := protocol.NewPacketReader(p.Data).VarInt()
					return err == nil && id == cartID
				default:
					return false
				}
			})
			if err != nil {
				t.Fatalf("775 viewer did not receive ordinary movement for minecart %d: %v", cartID, err)
			}
		})
	}
}

func assertMinecartFeatures(t *testing.T, peer *conformance.PlayClient, experimental bool) {
	t.Helper()
	var features protocol.Buffer
	if experimental {
		features.VarInt(2)
	} else {
		features.VarInt(1)
	}
	features.String("minecraft:vanilla")
	if experimental {
		features.String("minecraft:minecart_improvements")
	}
	for _, p := range peer.ConfigurationPackets() {
		if p.ID == server.IDConfigFeatureFlags {
			if !bytes.Equal(p.Data, features.Bytes()) {
				t.Fatalf("feature flags %x, want %x", p.Data, features.Bytes())
			}
			return
		}
	}
	t.Fatal("missing Configuration Feature Flags")
}

func assertExperimentalMinecartSteps(t *testing.T, peer *conformance.PlayClient) int32 {
	t.Helper()
	assertMinecartFeatures(t, peer, true)
	capturePlayCommand(t, peer, "tp @s 3.5 -60 5.5", server.IDPlaySyncPos)
	capturePlayCommand(t, peer, "fill 2 -61 2 13 -61 2 redstone_block")
	capturePlayCommand(t, peer, "fill 2 -60 2 13 -60 2 powered_rail[shape=east_west,powered=true]")
	const moveCart = 0x37
	frames := capturePlayCommand(t, peer, "summon minecraft:minecart 4.5 -60 2.5 {Motion:[0.25d,0.0d,0.0d]}", moveCart)
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	var cartID int32
	for {
		if len(frames) == 0 {
			p, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool { return p.ID == moveCart })
			if err != nil {
				t.Fatalf("waiting for a multi-step minecart packet: %v", err)
			}
			frames = append(frames, p)
		}
		p := frames[0]
		frames = frames[1:]
		if p.ID != moveCart {
			continue
		}
		move, err := conformance.DecodeMinecartMovement(p.Data)
		if err != nil || len(move.Steps) == 0 || move.EntityID <= 0 || move.EntityID == peer.EntityID {
			t.Fatalf("invalid minecart movement %x: %+v, %v", p.Data, move, err)
		}
		if cartID == 0 {
			cartID = move.EntityID
		}
		if move.EntityID != cartID {
			t.Fatalf("minecart movement changed entity ID from %d to %d", cartID, move.EntityID)
		}
		if len(move.Steps) > 1 {
			first, last := move.Steps[0], move.Steps[len(move.Steps)-1]
			if last.Position[0] <= first.Position[0] || first.Position[2] != 2.5 || last.Position[2] != 2.5 || last.Weight <= 0 {
				t.Fatalf("unexpected steps on the east-west rail: %+v", move.Steps)
			}
			return move.EntityID
		}
	}
}
