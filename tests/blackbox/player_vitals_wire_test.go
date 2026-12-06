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

func TestPlayerVitalsWireParity(t *testing.T) {
	const name = "VitalsWire"
	targets := requireBlackboxFiles(t, map[string]string{"gamemode": "survival"}, map[string]string{"ops.json": opsJSONFor(name)}, func(s *server.Server) {
		s.GameMode = server.GameModeSurvival
		s.SetOpLevel(name, 4)
	})
	defer targets.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			peer := openChatTestPeer(t, target.addr, name)
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			assertBody := func(cmd string, id int32, want []byte, match func([]byte) bool) {
				t.Helper()
				if err := peer.Command(cmd); err != nil {
					t.Fatal(err)
				}
				p, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool {
					return p.ID == id && (match == nil || match(p.Data))
				})
				if err != nil || !bytes.Equal(p.Data, want) {
					t.Fatalf("%q packet %#x body %x, want %x: %v", cmd, id, p.Data, want, err)
				}
			}
			capturePlayCommand(t, peer, "gamerule minecraft:natural_health_regeneration false")
			for _, step := range []struct {
				cmd  string
				body []byte
			}{
				{"experience add @s 20 points", []byte{0x3e, 0xba, 0x2e, 0x8b, 2, 20}},
				{"experience set @s 4 points", []byte{0x3e, 0xba, 0x2e, 0x8c, 2, 20}},
				{"experience set @s 7 levels", []byte{0x3e, 0xba, 0x2e, 0x8c, 7, 20}},
			} {
				assertBody(step.cmd, server.IDPlaySetExperience, step.body, nil)
			}
			capturePlayCommand(t, peer, "effect give @s minecraft:saturation 1 1 true")
			saturated := false
			for !saturated && ctx.Err() == nil {
				for _, p := range capturePlayCommand(t, peer, `execute if data entity @s {foodSaturationLevel:9.0f} run tellraw @s "VITALS_SATURATED"`) {
					if bytes.Contains(p.Data, []byte("VITALS_SATURATED")) {
						saturated = true
					}
				}
			}
			if !saturated {
				t.Fatal("saturation change did not reach player state")
			}
			assertBody("damage @s 3 minecraft:generic", server.IDPlaySetHealth,
				[]byte{0x41, 0x88, 0, 0, 20, 0x41, 0x10, 0, 0}, func(body []byte) bool {
					value, err := protocol.NewPacketReader(body).Float()
					return err == nil && value == 17
				})
		})
	}
}
