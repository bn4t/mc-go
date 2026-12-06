package blackbox

import (
	"context"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestPlayerEffectFlagsWireParity(t *testing.T) {
	const subjectName = "EffectFlags"
	targets := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor(subjectName, "FlagsObserver", "FlagsLate")}, nil)
	defer targets.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			subject := openChatTestPeer(t, target.addr, subjectName)
			observer := openChatTestPeer(t, target.addr, "FlagsObserver")
			capturePlayCommand(t, subject, "tp @s 0.5 -60 0.5", server.IDPlaySyncPos)
			capturePlayCommand(t, observer, "tp @s 2.5 -60 0.5", server.IDPlaySyncPos)
			if err := subject.Move(0.5, -60, 0.5, 0, 0, true); err != nil {
				t.Fatal(err)
			}
			if err := observer.Move(2.5, -60, 0.5, 0, 0, true); err != nil {
				t.Fatal(err)
			}
			// Shared flags are the first field of the sorted entity-data
			// packet when present. Later fields can vary with effects.
			matches := func(p conformance.Packet, want byte) bool {
				if p.ID != server.IDPlayEntityMetadata {
					return false
				}
				r := protocol.NewPacketReader(p.Data)
				id, idErr := r.VarInt()
				index, indexErr := r.Byte()
				serializer, kindErr := r.VarInt()
				flags, flagErr := r.Byte()
				return idErr == nil && indexErr == nil && kindErr == nil && flagErr == nil &&
					id == subject.EntityID && index == 0 && serializer == 0 && flags == want
			}
			wait := func(peer *conformance.PlayClient, want byte, existing ...conformance.Packet) {
				t.Helper()
				for _, p := range existing {
					if matches(p, want) {
						return
					}
				}
				ctx, cancel := context.WithTimeout(t.Context(), 7*time.Second)
				defer cancel()
				if _, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool { return matches(p, want) }); err != nil {
					t.Fatalf("%s waiting for shared flags %#x: %v", peer.Username(), want, err)
				}
			}
			sendChatWirePacket(t, subject, server.IDPlayPlayerInputSB, []byte{0x20})
			wait(observer, 0x02)
			sendChatWirePacket(t, subject, server.IDPlayPlayerInputSB, []byte{0})
			wait(observer, 0x00)

			step := func(command string, flags byte, watchers ...*conformance.PlayClient) {
				t.Helper()
				packets := capturePlayCommand(t, subject, command, server.IDPlayEntityMetadata)
				wait(subject, flags, packets...)
				for _, watcher := range watchers {
					wait(watcher, flags)
				}
			}
			step("effect give @s minecraft:glowing infinite 0 true", 0x40, observer)
			step("effect give @s minecraft:invisibility infinite 0 true", 0x60, observer)
			late := openChatTestPeer(t, target.addr, "FlagsLate")
			pairing := append(late.InitialPackets(), capturePlayCommand(t, late, "tp @s 4.5 -60 0.5",
				server.IDPlaySyncPos, server.IDPlayEntityMetadata)...)
			if err := late.Move(4.5, -60, 0.5, 0, 0, true); err != nil {
				t.Fatal(err)
			}
			wait(late, 0x60, pairing...)
			step("effect clear @s minecraft:glowing", 0x20, observer, late)
			step("effect clear @s", 0x00, observer, late)
			step("effect give @s minecraft:glowing 2 0 true", 0x40, observer, late)
			for _, peer := range []*conformance.PlayClient{subject, observer, late} {
				wait(peer, 0x00)
			}
		})
	}
}
