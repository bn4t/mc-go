//go:build blackbox

package blackbox

import (
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestRespawnAttackWireParity(t *testing.T) {
	withRespawnTarget(t, "AttackReturn", "AttackSetup", "iron_golem", func(a *entityReachProbe, p *respawnGraceProbe, target, before int32) {
		t, ctx, c := p.t, p.ctx, p.c
		attack := func(id int32) {
			t.Helper()
			sendChatWirePacket(t, c, server.IDPlayAttackSB, protocol.AppendVarInt(nil, id))
		}
		hits := 0
		observe := func(packet conformance.Packet) {
			p.observe(packet)
			if packet.ID == server.IDPlayDisconnect {
				assertChatDisconnect(t, ctx, c, packet, "multiplayer.disconnect.invalid_entity_attacked")
				t.Fatal("self attack disconnected before Player Loaded")
			}
			if packet.ID == server.IDPlayDamageEvent {
				id, err := protocol.NewPacketReader(packet.Data).VarInt()
				if err != nil || id != target {
					t.Fatalf("unexpected damage %x", packet.Data)
				}
				hits++
			}
		}
		check := func(stage string, want float32, events int) {
			t.Helper()
			a.query(c.EntityID, observe)
			end := p.frame + 4
			waitNoteUsePacket(t, ctx, c, stage+" frames", func(packet conformance.Packet) bool {
				observe(packet)
				return p.frame >= end
			})
			hp := a.query(target, observe)["Health"]
			t.Logf("%s frames %d health %v hits %d", stage, p.frame-before, hp, hits)
			if !p.resident || p.frame < before || p.frame-before >= 60 {
				t.Fatalf("%s column %t frames %d to %d", stage, p.resident, before, p.frame)
			}
			if hp != want || hits != events {
				t.Errorf("%s health %v events %d want %v/%d", stage, hp, hits, want, events)
			}
		}
		check("ready", 100, 0)
		attack(target)
		check("early attack", 100, 0)
		attack(c.EntityID)
		check("early self", 100, 0)
		sendChatWirePacket(t, c, server.IDPlayPlayerLoadedSB, nil)
		sendChatWirePacket(t, c, server.IDPlayMoveStatusSB, []byte{1})
		check("loaded", 100, 0)
		attack(target)
		check("attack", 99, 1)
		attack(c.EntityID)
		packet := waitNoteUsePacket(t, ctx, c, "self attack", func(packet conformance.Packet) bool {
			return packet.ID == server.IDPlayDisconnect
		})
		assertChatDisconnect(t, ctx, c, packet, "multiplayer.disconnect.invalid_entity_attacked")
	})
}
