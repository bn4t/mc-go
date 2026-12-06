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

func TestNativeExperimentalMinecartSteps(t *testing.T) {
	const op = "MinecartProbe"
	jar := blackboxJar(t)
	port, ok := freePort()
	if !ok {
		t.Skip("loopback binds blocked in this environment")
	}
	addr, stop := startVanillaCfgFiles(t, jar, port, map[string]string{
		"initial-enabled-packs": "vanilla,minecart_improvements",
		"view-distance":         "2",
		"simulation-distance":   "2",
	}, map[string]string{"ops.json": opsJSONFor(op)})
	defer stop()
	peer := openChatTestPeer(t, addr, op)
	var features protocol.Buffer
	features.VarInt(2)
	features.String("minecraft:vanilla")
	features.String("minecraft:minecart_improvements")
	var negotiated bool
	for _, p := range peer.ConfigurationPackets() {
		if p.ID == server.IDConfigFeatureFlags {
			negotiated = bytes.Equal(p.Data, features.Bytes())
		}
	}
	if !negotiated {
		t.Fatal("missing experimental minecart feature flags")
	}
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
			return
		}
	}
}
