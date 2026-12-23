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

// Check the existing viewer's replacement spawn before the owner sends
// any fresh controls. Releasing both keys must not generate a transition.
func TestRespawnHeldInputWireParity(t *testing.T) {
	const name = "InputReturn"
	withRespawnPeers(t, name, "InputSetup", func(a, w *entityReachProbe, p *respawnGraceProbe) {
		t, c := p.t, p.c
		var owner, viewer []string
		var bundled bool
		var firstFrame bool
		observe := func(dst *[]string) func(conformance.Packet) {
			return func(packet conformance.Packet) {
				r := protocol.NewPacketReader(packet.Data)
				switch packet.ID {
				case server.LatestVersion().IDs.PlayBundleDelimiter:
					if dst == &viewer {
						bundled = !bundled
					}
				case server.IDPlayRemoveEntity:
					n, err := r.VarInt()
					if err != nil || n < 0 || int(n) > r.Remaining() {
						t.Fatalf("remove %x", packet.Data)
					}
					for range n {
						id, err := r.VarInt()
						if err != nil {
							t.Fatal(err)
						}
						if id == c.EntityID {
							*dst = append(*dst, "remove")
						}
					}
				case server.IDPlaySpawnEntity:
					id, x := r.VarInt()
					uuid, y := r.UUID()
					if x != nil || y != nil {
						t.Fatalf("spawn %x", packet.Data)
					}
					if id == c.EntityID {
						if uuid != server.OfflineUUID(name) {
							t.Fatal("wrong replacement identity")
						}
						*dst = append(*dst, "spawn")
					}
				case server.IDPlayEntityMetadata:
					id, err := r.VarInt()
					if err != nil {
						t.Fatal(err)
					}
					if id == c.EntityID {
						entry := fmt.Sprintf("%x", packet.Data[len(packet.Data)-r.Remaining():])
						if dst == &viewer && bundled {
							entry = "paired " + entry
						}
						if dst == &owner && firstFrame && p.frame != p.respawnFrame {
							t.Errorf("replacement metadata at %d want %d", p.frame, p.respawnFrame)
						}
						*dst = append(*dst, entry)
					}
				}
			}
		}
		own := observe(&owner)
		read := func(packet conformance.Packet) { p.observe(packet); own(packet) }
		settle := func(label string) {
			a.query(c.EntityID, read)
			end := p.frame + 4
			waitNoteUsePacket(t, p.ctx, c, label, func(packet conformance.Packet) bool { read(packet); return p.frame >= end })
			w.query(c.EntityID, observe(&viewer))
			t.Logf("%s owner %v viewer %v", label, owner, viewer)
		}
		check := func(label string, want ...string) {
			t.Helper()
			settle(label)
			if !slices.Equal(owner, want) || !slices.Equal(viewer, want) {
				t.Errorf("%s owner %v viewer %v want %v", label, owner, viewer, want)
			}
			owner, viewer = nil, nil
		}
		sprint := func(action int32) {
			var b protocol.Buffer
			b.VarInt(c.EntityID)
			b.VarInt(action)
			b.VarInt(0)
			sendChatWirePacket(t, c, server.IDPlayPlayerCommandSB, b.Bytes())
		}
		input := func(keys byte) { sendChatWirePacket(t, c, server.IDPlayPlayerInputSB, []byte{keys}) }
		hold := func(phase string) {
			sprint(1)
			check(phase+" sprint", "000008ff")
			input(0x20)
			check(phase+" shift", "00000aff", "061405ff")
		}
		settle("initial")
		owner, viewer = nil, nil
		hold("original")
		// The first tracker update can arrive before the chunk batch.
		p.onReplacement = own
		firstFrame = true
		before := p.respawn("input", [3]float64{8.5, -59.9, 3.5})
		settle("replacement")
		firstFrame = false
		const health = "090341a00000ff"
		if !slices.Equal(owner, []string{health}) || !slices.Equal(viewer, []string{"remove", "spawn", "paired " + health, health}) {
			t.Errorf("replacement owner %v viewer %v", owner, viewer)
		}
		owner, viewer = nil, nil
		sendChatWirePacket(t, c, server.IDPlayPlayerLoadedSB, nil)
		sendChatWirePacket(t, c, server.IDPlayMoveStatusSB, []byte{1})
		check("loaded")
		input(0)
		sprint(2)
		check("release")
		hold("replacement")
		if !p.resident || p.frame-before >= 60 {
			t.Fatalf("lost column or expired grace at %d", p.frame-before)
		}
	})
}
