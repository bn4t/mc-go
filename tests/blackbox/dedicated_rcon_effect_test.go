//go:build blackbox

package blackbox

import (
	"context"
	"strings"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestDedicatedRCONEffectParity(t *testing.T) {
	jar := blackboxJar(t)
	for _, name := range []string{"vanilla", "mc-go"} {
		t.Run(name, func(t *testing.T) {
			port, rconPort := rconIPv4FixturePorts(t)
			dir := t.TempDir()
			props := dedicatedConsoleProperties(rconPort, false)
			var addr string
			var wait func() int
			if name == "vanilla" {
				addr, _, wait = vanillaConsole(t, jar, port, props, nil, dir)
			} else {
				writeVanillaServerDir(t, dir, port, props, nil)
				process := startDedicatedConsole(t, dir, port)
				addr, wait = process.addr, process.wait
			}
			control := dedicatedConsoleRCON(t, rconPort)
			rconSend(t, control, 80, 2, "setworldspawn 96 -60 96 0 0")
			if id, typ, output := rconPkt(t, control); id != 80 || typ != 0 || !strings.HasPrefix(output, "Set the world spawn point to 96, -60, 96 ") {
				t.Fatalf("setworldspawn reply id=%d type=%d text=%q", id, typ, output)
			}
			guest := openChatTestPeer(t, addr, "EffectPeer")
			t.Run("origin", func(t *testing.T) {
				checkRCONIPv4Reply(t, control, 81, "effect give @p[distance=..32] speed 30 1", "Applied effect Speed to EffectPeer")
				checkRemoteEffectUpdate(t, guest, "speed", 1)
				checkRCONIPv4Reply(t, control, 82, "effect clear EffectPeer speed", "Removed effect Speed from EffectPeer")
				checkRemoteEffectRemoval(t, guest, "speed")
			})
			remoteName := openChatTestPeer(t, addr, "RCON")
			t.Run("source", func(t *testing.T) {
				checkRCONIPv4Reply(t, control, 83, "effect give RCON resistance 30", "Applied effect Resistance to RCON")
				checkRemoteEffectUpdate(t, remoteName, "resistance", 0)
				checkRCONIPv4Reply(t, control, 84, "effect clear", "An entity is required to run this command here")
				checkRCONIPv4Reply(t, control, 85, "effect clear @s", "No entity was found")
				checkRCONIPv4Reply(t, control, 86, "effect give @s speed 30", "No entity was found")
				checkRCONIPv4Reply(t, control, 87, "effect clear RCON resistance", "Removed effect Resistance from RCON")
				checkRemoteEffectRemoval(t, remoteName, "resistance")
			})
			t.Run("targets", func(t *testing.T) {
				checkRCONIPv4Reply(t, control, 88, "effect give @a speed 30 1", "Applied effect Speed to 2 targets")
				checkRemoteEffectUpdate(t, guest, "speed", 1)
				checkRemoteEffectUpdate(t, remoteName, "speed", 1)
				checkRCONIPv4Reply(t, control, 89, "effect clear @a speed", "Removed effect Speed from 2 targets")
				checkRemoteEffectRemoval(t, guest, "speed")
				checkRemoteEffectRemoval(t, remoteName, "speed")
				checkRCONIPv4Reply(t, control, 90, "effect give @a[name=Absent] speed", "No entity was found")
				checkRCONIPv4Reply(t, control, 91, "effect clear Absent speed", "No entity was found")
			})
			checkRCONIPv4Reply(t, control, 92, "stop", "Stopping the server")
			if code := wait(); code != 0 {
				t.Fatalf("RCON stop exited with code %d", code)
			}
		})
	}
}

func checkRemoteEffectUpdate(t *testing.T, peer *conformance.PlayClient, name string, amp int32) {
	t.Helper()
	id, _ := server.MobEffectID(name)
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
	defer cancel()
	if _, err := peer.WaitPacket(ctx, func(packet conformance.Packet) bool {
		effect, own := decodeRestoredEffect(t, packet, peer.EntityID)
		if !own || effect.id != id {
			return false
		}
		if want := (restoredEffectWire{id: id, amp: amp, duration: 600, flags: 14}); effect != want {
			t.Fatalf("%s received effect %+v, want %+v", peer.Username(), effect, want)
		}
		t.Logf("%s received %s for %d ticks with amplifier %d", peer.Username(), name, effect.duration, effect.amp)
		return true
	}); err != nil {
		t.Fatalf("%s did not receive %s: %v", peer.Username(), name, err)
	}
}

func checkRemoteEffectRemoval(t *testing.T, peer *conformance.PlayClient, name string) {
	t.Helper()
	id, _ := server.MobEffectID(name)
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
	defer cancel()
	if _, err := peer.WaitPacket(ctx, func(packet conformance.Packet) bool {
		if packet.ID != server.IDPlayRemoveMobEffect {
			return false
		}
		reader := protocol.NewPacketReader(packet.Data)
		owner, ownerErr := reader.VarInt()
		effect, effectErr := reader.VarInt()
		if ownerErr != nil || effectErr != nil || reader.Remaining() != 0 {
			t.Fatalf("malformed Remove Mob Effect %x", packet.Data)
		}
		return owner == peer.EntityID && effect == id
	}); err != nil {
		t.Fatalf("%s did not receive removal of %s: %v", peer.Username(), name, err)
	}
}
