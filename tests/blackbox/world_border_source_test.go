//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"reflect"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestWorldBorderSourceFrameParity(t *testing.T) {
	const overworldName, netherName = "BorderOverworld", "BorderNether"
	const changeCenter = "execute positioned 82.0 90 -126.0 in minecraft:the_nether run worldborder center ~ ~"
	ids := server.LatestVersion().IDs
	targets := requireBlackboxFiles(t, map[string]string{"view-distance": "2", "simulation-distance": "2"}, map[string]string{
		"ops.json": opsJSONFor(overworldName, netherName),
	}, func(s *server.Server) {
		s.ViewDistance, s.SimulationDistance = 2, 2
	})
	defer targets.cleanup()

	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
			defer cancel()
			overworld := compactSaveOpen(t, ctx, target.addr, 776, overworldName)
			nether := compactSaveOpen(t, ctx, target.addr, 776, netherName)

			serial := 0
			fence := func(client *conformance.PlayClient, label string) []conformance.Packet {
				t.Helper()
				serial++
				fenceCtx, stop := context.WithTimeout(ctx, 15*time.Second)
				defer stop()
				var packets []conformance.Packet
				err := compactSaveFence(fenceCtx, client, fmt.Sprintf("border-source-%d", serial), func(p conformance.Packet) {
					switch p.ID {
					case ids.PlaySystemChatCB, ids.PlaySetBorderCenter, ids.PlaySetBorderSize:
						packets = append(packets, p)
					}
				})
				if err != nil {
					t.Fatalf("%s command fence: %v", label, err)
				}
				return packets
			}
			command := func(client *conformance.PlayClient, text string) []conformance.Packet {
				t.Helper()
				if err := client.Command(text); err != nil {
					t.Fatalf("send %q: %v", text, err)
				}
				return fence(client, text)
			}
			reply := func(packets []conformance.Packet, key string, want ...any) {
				t.Helper()
				for _, p := range packets {
					if p.ID != ids.PlaySystemChatCB {
						continue
					}
					gotKey, args, ok := componentArgs(fmt.Sprintf("%#x:%s", p.ID, p.Data))
					if ok && gotKey == key {
						t.Logf("%s arguments %v", key, args)
						if !reflect.DeepEqual(args, want) {
							t.Errorf("%s arguments = %#v, want %#v", key, args, want)
						}
						return
					}
				}
				t.Errorf("missing command receipt %q", key)
			}

			if err := nether.Command("execute in minecraft:the_nether run tp @s 8.5 110.0 8.5"); err != nil {
				t.Fatal(err)
			}
			respawn := mixedWait(t, nether, func(p conformance.Packet) bool { return p.ID == server.IDPlayRespawn })
			if got := decodeRespawnBlackbox(t, "border observer", respawn.Data).dim; got != "minecraft:the_nether" {
				t.Fatalf("border observer dimension = %q, want Nether", got)
			}
			mixedWait(t, nether, func(p conformance.Packet) bool { return p.ID == server.IDPlaySyncPos })
			mixedSend(t, nether, server.IDPlayPlayerLoadedSB, nil)
			fence(nether, "Nether arrival")

			// Seed through physical sessions so a shared routing error in the
			// framed setter and getter cannot make the dimension query pass.
			seed := func(client *conformance.PlayClient, diameter float64) {
				t.Helper()
				packets := command(client, fmt.Sprintf("worldborder set %.0f", diameter))
				reply(packets, "commands.worldborder.set.immediate", fmt.Sprintf("%.1f", diameter))
				count := 0
				for _, p := range packets {
					if p.ID == ids.PlaySetBorderSize {
						count++
						r := protocol.NewPacketReader(p.Data)
						if got, err := r.Double(); err != nil || got != diameter || r.Remaining() != 0 {
							t.Errorf("Set Border Size = %x, want one double %.0f", p.Data, diameter)
						}
					}
				}
				if count != 1 {
					t.Errorf("setting diameter %.0f sent %d Set Border Size packets, want one", diameter, count)
				}
			}
			seed(overworld, 1024)
			seed(nether, 2048)
			reply(command(overworld, "worldborder get"), "commands.worldborder.get", "1024")
			reply(command(overworld, "execute in minecraft:the_nether run worldborder get"), "commands.worldborder.get", "2048")

			overworldPackets := command(overworld, changeCenter)
			reply(overworldPackets, "commands.worldborder.center.success", "10.25", "-15.75")
			for _, p := range overworldPackets {
				if p.ID == ids.PlaySetBorderCenter {
					t.Errorf("Overworld received Set Border Center for Nether command: %x", p.Data)
				}
			}
			// The command's fence has completed before this one is sent, so
			// both counts are bounded by a receipt on their own connection.
			count := 0
			for _, p := range fence(nether, "Nether center update") {
				if p.ID != ids.PlaySetBorderCenter {
					continue
				}
				count++
				r := protocol.NewPacketReader(p.Data)
				x, xErr := r.Double()
				z, zErr := r.Double()
				t.Logf("Nether Set Border Center (%g, %g)", x, z)
				if xErr != nil || zErr != nil || x != 10.25 || z != -15.75 || r.Remaining() != 0 {
					t.Errorf("Nether Set Border Center = %x, want doubles 10.25 and -15.75", p.Data)
				}
			}
			if count != 1 {
				t.Errorf("Nether received %d Set Border Center packets, want one", count)
			}
		})
	}
}
