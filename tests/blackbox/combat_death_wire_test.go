package blackbox

import (
	"bytes"
	"context"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestCombatDeathWireParity(t *testing.T) {
	const name = "DeathWire"
	targets := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor(name)}, nil)
	defer targets.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			peer := openChatTestPeer(t, target.addr, name)
			capturePlayCommand(t, peer, "gamemode survival")
			for _, rule := range []string{"true", "false"} {
				capturePlayCommand(t, peer, "gamerule minecraft:show_death_messages "+rule)
				var body []byte
				var replies []string
				for _, p := range capturePlayCommand(t, peer, "kill @s", server.IDPlayCombatDeath) {
					if p.ID == server.IDPlayCombatDeath {
						if body != nil {
							t.Fatalf("show_death_messages=%s sent duplicate combat death packets", rule)
						}
						body = p.Data
					} else {
						replies = append(replies, chatKey(p.Data))
					}
				}
				if body == nil {
					t.Fatalf("show_death_messages=%s sent no combat death packet, feedback %v", rule, replies)
				}
				if broadcast := slices.Contains(replies, "death.attack.genericKill"); broadcast != (rule == "true") {
					t.Fatalf("show_death_messages=%s broadcast = %v, feedback %v", rule, broadcast, replies)
				}
				r := protocol.NewPacketReader(body)
				id, idErr := r.VarInt()
				message, messageErr := r.UnnamedTag()
				if idErr != nil || id != peer.EntityID || messageErr != nil || r.Remaining() != 0 {
					t.Fatalf("show_death_messages=%s combat death body %x (id error %v, message error %v)", rule, body, idErr, messageErr)
				}
				if rule == "false" {
					if message != "" {
						t.Fatalf("hidden death message = %#v, want an empty string", message)
					}
					continue
				}
				component, ok := message.(map[string]any)
				if !ok || component["translate"] != "death.attack.genericKill" || !bytes.Contains(body, []byte(name)) {
					t.Fatalf("displayed death message = %#v", message)
				}
				sendChatWirePacket(t, peer, server.IDPlayClientStatusSB, []byte{0})
				ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
				if _, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool { return p.ID == server.IDPlayRespawn }); err != nil {
					cancel()
					t.Fatalf("respawn after displayed death: %v", err)
				}
				if _, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool { return p.ID == server.IDPlaySyncPos }); err != nil {
					cancel()
					t.Fatalf("respawn position: %v", err)
				}
				cancel()
				sendChatWirePacket(t, peer, server.IDPlayPlayerLoadedSB, nil)
				assertPlayControlOutcome(t, peer, "")
			}
		})
	}
}
