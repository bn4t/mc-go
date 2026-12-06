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

func TestPlayerEffectRecipientWireParity(t *testing.T) {
	const actor, observer = "EffectSender", "EffectObserver"
	targets := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor(actor)}, nil)
	defer targets.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			watcher := openChatTestPeer(t, target.addr, observer)
			peer := openChatTestPeer(t, target.addr, actor)
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			if _, err := watcher.WaitPacket(ctx, func(packet conformance.Packet) bool {
				if packet.ID != server.IDPlaySpawnEntity {
					return false
				}
				id, err := protocol.NewPacketReader(packet.Data).VarInt()
				return err == nil && id == peer.EntityID
			}); err != nil {
				t.Fatalf("observer did not begin tracking %s: %v", actor, err)
			}
			const update, remove = server.IDPlayUpdateMobEffect, server.IDPlayRemoveMobEffect
			check := func(command string, effectPacket int32, want []byte) {
				t.Helper()
				var bodies [][]byte
				for _, p := range capturePlayCommand(t, peer, command, update, remove) {
					if p.ID == effectPacket {
						bodies = append(bodies, p.Data)
					} else if p.ID == update || p.ID == remove {
						t.Fatalf("%q sent unexpected effect packet %#x with body %x", command, p.ID, p.Data)
					}
				}
				if len(bodies) != 1 || !bytes.Equal(bodies[0], want) {
					t.Fatalf("%q sent owner effect bodies %x, want %x", command, bodies, want)
				}
				for _, p := range capturePlayCommand(t, watcher, "version", update, remove) {
					if p.ID == update || p.ID == remove {
						t.Errorf("%q sent observer effect packet %#x with body %x", command, p.ID, p.Data)
					}
				}
			}
			speed, _ := server.MobEffectID("speed")
			var prefix, added, changed protocol.Buffer
			prefix.VarInt(peer.EntityID)
			prefix.VarInt(speed)
			added.Raw(prefix.Bytes())
			added.VarInt(0)
			added.VarInt(-1)
			added.Byte(0x0e)
			changed.Raw(prefix.Bytes())
			changed.VarInt(1)
			changed.VarInt(-1)
			changed.Byte(0x06)
			check("effect give @s speed infinite", update, added.Bytes())
			check("effect give @s speed infinite 1", update, changed.Bytes())
			check("effect clear @s speed", remove, prefix.Bytes())
		})
	}
}
