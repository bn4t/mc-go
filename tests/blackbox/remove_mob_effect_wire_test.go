package blackbox

import (
	"bytes"
	"testing"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestRemoveMobEffectWireParity(t *testing.T) {
	const op = "EffectWire"
	targets := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor(op)}, nil)
	defer targets.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			peer := openChatTestPeer(t, target.addr, op)
			for _, name := range []string{"speed", "slowness"} {
				packets := capturePlayCommand(t, peer, "effect give @s minecraft:"+name+" infinite", server.IDPlayUpdateMobEffect)
				var sawUpdate bool
				for _, p := range packets {
					sawUpdate = sawUpdate || p.ID == server.IDPlayUpdateMobEffect
				}
				if !sawUpdate {
					t.Fatalf("giving %s produced no Update Mob Effect packet", name)
				}
			}
			for _, step := range []struct{ command, removed string }{
				{"effect clear @s minecraft:speed", "speed"},
				{"effect clear @s minecraft:speed", ""},
				{"effect clear @s", "slowness"},
			} {
				packets := capturePlayCommand(t, peer, step.command, server.IDPlayRemoveMobEffect)
				var got [][]byte
				for _, p := range packets {
					if p.ID == server.IDPlayRemoveMobEffect {
						got = append(got, p.Data)
					}
				}
				if step.removed == "" {
					if len(got) != 0 {
						t.Fatalf("%q repeated an effect removal: %x", step.command, got)
					}
					continue
				}
				effect, ok := server.MobEffectID(step.removed)
				if !ok {
					t.Fatalf("unknown fixture effect %q", step.removed)
				}
				var want protocol.Buffer
				want.VarInt(peer.EntityID)
				want.VarInt(effect)
				if len(got) != 1 || !bytes.Equal(got[0], want.Bytes()) {
					t.Fatalf("%q sent effect removals %x, want %x", step.command, got, want.Bytes())
				}
			}
		})
	}
}
