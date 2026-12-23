//go:build blackbox

package blackbox

import (
	"fmt"
	"slices"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// Count from Respawn, not Combat Death. The connection never reports
// Player Loaded or sends movement on the replacement body.
func TestRespawnEntityGraceWireParity(t *testing.T) {
	withRespawnPeers(t, "QuietReturn", "QuietSetup", func(a, w *entityReachProbe, p *respawnGraceProbe) {
		t, c := p.t, p.c
		target := oldBodyTarget(w, p, "iron_golem")
		p.respawn("quiet", [3]float64{8.5, -59.9, 3.5})
		elapsed := func() int32 { return p.frame - p.respawnFrame }
		p.wait("quiet replacement", func(conformance.Packet) bool { return elapsed() >= 40 })
		var changes []string
		var ownerHits, viewerHits int
		damage := func(packet conformance.Packet, hits *int) {
			if packet.ID != server.IDPlayDamageEvent {
				return
			}
			id, err := protocol.NewPacketReader(packet.Data).VarInt()
			if err != nil || id != target {
				t.Fatalf("unexpected damage event %x", packet.Data)
			}
			*hits++
		}
		read := func(packet conformance.Packet) {
			p.observe(packet)
			damage(packet, &ownerHits)
			if packet.ID == server.IDPlayEntityMetadata {
				r := protocol.NewPacketReader(packet.Data)
				id, err := r.VarInt()
				if err != nil {
					t.Fatal(err)
				}
				if id == c.EntityID {
					changes = append(changes, fmt.Sprintf("%d:%x", elapsed(), packet.Data[len(packet.Data)-r.Remaining():]))
				}
			}
		}
		if hp := a.query(target, read)["Health"]; hp != float32(100) {
			t.Fatalf("initial golem health %v", hp)
		}
		// Fence off the Damage Event for the original player's death on
		// the other stream before counting damage from either attempt.
		if hp := w.query(target, nil)["Health"]; hp != float32(100) {
			t.Fatalf("initial viewer golem health %v", hp)
		}
		advance := func(frame int32) {
			waitNoteUsePacket(t, p.ctx, c, "replacement clock", func(packet conformance.Packet) bool { read(packet); return elapsed() >= frame })
		}
		for _, frame := range []int32{59, 60} {
			advance(frame)
			first := a.requestQuery(c.EntityID)
			sendShiftInteraction(t, c, target, 1)
			sendChatWirePacket(t, c, server.IDPlayAttackSB, protocol.AppendVarInt(nil, target))
			last := a.requestQuery(target)
			a.queryReply(first, read)
			start := elapsed()
			hp := a.queryReply(last, read)["Health"]
			if start != frame || elapsed() != frame || !p.resident {
				t.Fatalf("frame %d receipts %d/%d resident %t", frame, start, elapsed(), p.resident)
			}
			want := float32(100)
			if frame == 60 {
				want = 99
			}
			t.Logf("frame %d health %v changes %v", frame, hp, changes)
			if hp != want {
				t.Errorf("frame %d golem health %v want %v", frame, hp, want)
			}
		}
		advance(65)
		hp := w.query(target, func(packet conformance.Packet) { damage(packet, &viewerHits) })["Health"]
		t.Logf("owner hits %d viewer hits %d golem health %v metadata %v", ownerHits, viewerHits, hp, changes)
		if hp != float32(99) || ownerHits != 0 || viewerHits != 1 || !slices.Equal(changes, []string{"60:000002ff", "61:061405ff"}) {
			t.Errorf("wrong damage audience, health or Shift transition")
		}
	})
}
