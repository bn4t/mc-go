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

func TestMountedEffectWireParity(t *testing.T) {
	const rider, observer = "EffectRider", "MountedWatch"
	targets := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor(rider, observer)}, nil)
	defer targets.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			peer := openChatTestPeer(t, target.addr, rider)
			watcher := openChatTestPeer(t, target.addr, observer)
			capturePlayCommand(t, peer, "tp @s 0.5 -60 0.5", server.IDPlaySyncPos)
			capturePlayCommand(t, watcher, "tp @s 3.5 -60 0.5", server.IDPlaySyncPos)
			if err := peer.Command("summon cow 1.5 -60 0.5 {NoAI:1b}"); err != nil {
				t.Fatal(err)
			}
			wait := func(client *conformance.PlayClient, match func(conformance.Packet) bool) conformance.Packet {
				t.Helper()
				ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
				defer cancel()
				p, err := client.WaitPacket(ctx, match)
				if err != nil {
					t.Fatalf("%s waiting for a mounted effect or tracker packet: %v", client.Username(), err)
				}
				return p
			}
			cowType, _ := server.EntityTypeID("cow")
			var cow int32
			watchCow := func(p conformance.Packet) bool {
				if p.ID != server.IDPlaySpawnEntity {
					return false
				}
				r := protocol.NewPacketReader(p.Data)
				id, idErr := r.VarInt()
				_, uuidErr := r.UUID()
				kind, kindErr := r.VarInt()
				if idErr != nil || uuidErr != nil || kindErr != nil || kind != cowType || (cow != 0 && cow != id) {
					return false
				}
				cow = id
				return true
			}
			wait(peer, watchCow)
			wait(watcher, watchCow)
			const update, remove = server.IDPlayUpdateMobEffect, server.IDPlayRemoveMobEffect
			const selectCow = "@e[type=cow,limit=1,sort=nearest]"
			isEffect := func(p conformance.Packet) bool { return p.ID == update || p.ID == remove }
			assertSilent := func(client *conformance.PlayClient, command string) {
				t.Helper()
				for _, p := range capturePlayCommand(t, client, command, update, remove) {
					if isEffect(p) {
						t.Fatalf("%s received an unaddressed effect packet %#x, body %x", client.Username(), p.ID, p.Data)
					}
				}
			}
			passengers := func(mounted bool) {
				t.Helper()
				var want protocol.Buffer
				want.VarInt(cow)
				if mounted {
					want.VarInt(1)
					want.VarInt(peer.EntityID)
				} else {
					want.VarInt(0)
				}
				wait(watcher, func(p conformance.Packet) bool {
					if isEffect(p) {
						t.Fatalf("observer received mounted effect packet %#x, body %x", p.ID, p.Data)
					}
					return p.ID == server.LatestVersion().IDs.PlaySetPassengers && bytes.Equal(p.Data, want.Bytes())
				})
			}
			speed, _ := server.MobEffectID("speed")
			var key protocol.Buffer
			key.VarInt(cow)
			key.VarInt(speed)
			check := func(command string, kind, amplifier, duration int32) {
				t.Helper()
				var want protocol.Buffer
				want.Raw(key.Bytes())
				if kind == update {
					want.VarInt(amplifier)
					want.VarInt(duration)
					want.Byte(6)
				}
				if err := peer.Command(command); err != nil {
					t.Fatal(err)
				}
				p := wait(peer, isEffect)
				if p.ID != kind || !bytes.Equal(p.Data, want.Bytes()) {
					t.Fatalf("%q sent packet %#x body %x, want %#x body %x", command, p.ID, p.Data, kind, want.Bytes())
				}
			}
			assertSilent(peer, "effect give "+selectCow+" speed infinite")
			assertSilent(watcher, "version")
			check("ride @s mount "+selectCow, update, 0, -1)
			passengers(true)
			check("effect give "+selectCow+" speed infinite 1", update, 1, -1)
			check("effect clear "+selectCow+" speed", remove, 0, 0)
			check("effect give "+selectCow+" speed 1", update, 0, 20)
			if expired := wait(peer, isEffect); expired.ID != remove || !bytes.Equal(expired.Data, key.Bytes()) {
				t.Fatalf("mounted effect expiry sent packet %#x body %x, want Remove Mob Effect %x", expired.ID, expired.Data, key.Bytes())
			}
			check("effect give "+selectCow+" speed infinite 2", update, 2, -1)
			check("ride @s dismount", remove, 0, 0)
			passengers(false)
			assertSilent(peer, "effect clear "+selectCow+" speed")
			assertSilent(watcher, "version")
			assertSilent(peer, "effect give "+selectCow+" speed infinite")
			check("ride @s mount "+selectCow, update, 0, -1)
			passengers(true)
			if err := peer.Command("kill " + selectCow); err != nil {
				t.Fatal(err)
			}
			for _, client := range []*conformance.PlayClient{peer, watcher} {
				wait(client, func(p conformance.Packet) bool {
					if isEffect(p) {
						t.Fatalf("%s received effect packet during mount removal %#x, body %x", client.Username(), p.ID, p.Data)
					}
					if p.ID != server.IDPlayRemoveEntity {
						return false
					}
					r := protocol.NewPacketReader(p.Data)
					n, err := r.VarInt()
					for i := int32(0); err == nil && i < n; i++ {
						var id int32
						id, err = r.VarInt()
						if err == nil && id == cow {
							return true
						}
					}
					return false
				})
				assertSilent(client, "version")
			}
		})
	}
}
