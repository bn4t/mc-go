//go:build blackbox

package blackbox

import (
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestEntityAttackRangeWireParity(t *testing.T) {
	runEntityReach(t, "AttackRange", func(m *entityReachProbe) {
		t := m.t
		if hands := queryNoteUseHands(t, m.ctx, m.client, 74); hands != [2]noteUseStack{} {
			t.Fatal(hands)
		}
		m.cases(func(tc entityReachCase, limit float64) {
			damaged := m.attackGolem(tc.gap, tc.border)
			if damaged != (tc.gap <= limit && !tc.border) {
				t.Errorf("%+v attack mismatch damaged=%v", tc, damaged)
			}
		})
	})
}

func (m *entityReachProbe) attackGolem(gap float64, border bool) bool {
	t := m.t
	t.Helper()
	id, sel := m.target("iron_golem", 0.5+float64(float32(1.4))/2+gap)
	noteUseCondition(t, m.movingBorderDriver, "if data entity "+sel+" {Health:100f}")
	if border {
		movingBorderReply(t, m.command("worldborder set 6"), "commands.worldborder.set.immediate")
	}
	sendChatWirePacket(t, m.client, server.IDPlayAttackSB, protocol.AppendVarInt(nil, id))
	hits := 0
	targetTag := m.query(id, func(p conformance.Packet) {
		if p.ID == server.IDPlayDamageEvent {
			target, err := protocol.NewPacketReader(p.Data).VarInt()
			if err != nil || target != id {
				t.Fatalf("unexpected damage %x", p.Data)
			}
			hits++
		}
	})
	noteUseCondition(t, m.movingBorderDriver, "if entity "+sel)
	hp, ok := targetTag["Health"].(float32)
	if !ok || hp <= 0 || hp > 100 {
		t.Fatalf("unexpected golem health %v", targetTag["Health"])
	}
	damaged := hp < 100
	t.Logf("gap=%g border=%v damaged=%v events=%d", gap, border, damaged, hits)
	if hits > 1 || damaged != (hits == 1) {
		t.Errorf("damage events %d disagree with health change %v", hits, damaged)
	}
	return damaged
}
