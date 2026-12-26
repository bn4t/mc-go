//go:build blackbox

package blackbox

import (
	"bytes"
	"path/filepath"
	"slices"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/server"
)

// Commands create the bar and assign two real players. There is no
// command for the presentation flags. On vanilla the local test driver
// calls only the three public setters on that existing bar.
func TestBossbarPropertiesWireParity(t *testing.T) {
	const actor, viewer, other = "FlagActor", "FlagViewer", "FlagOther"
	const id = "test:flags"
	const event = 0x09
	var host *server.Server
	goWorld := filepath.Join(t.TempDir(), "world")
	files := map[string]string{"ops.json": opsJSONFor(actor, viewer, other)}
	tg, port := requireNativePacketTargets(t, files, func(s *server.Server) {
		host = s
		s.WorldDir = goWorld
		for _, name := range []string{actor, viewer, other} {
			s.SetOpLevel(name, 4)
		}
	})
	defer tg.cleanup()
	for _, target := range []struct{ name, addr, world string }{
		{"vanilla", tg.vanilla, filepath.Join(vanillaDirForDebug, "world")}, {"mc-go", tg.mcgo, goWorld},
	} {
		t.Run(target.name, func(t *testing.T) {
			owner := openChatTestPeer(t, target.addr, actor)
			second := openChatTestPeer(t, target.addr, viewer)
			command := func(peer *conformance.PlayClient, cmd, receipt string) []conformance.Packet {
				t.Helper()
				packets := capturePlayCommand(t, peer, "bossbar "+cmd, event)
				movingBorderReply(t, packets, "commands.bossbar."+receipt)
				return packets
			}
			visible := func(p *conformance.PlayClient) []conformance.Packet {
				return command(p, "get "+id+" visible", "get.visible.visible")
			}
			hidden := func(p *conformance.PlayClient) []conformance.Packet {
				return command(p, "get "+id+" visible", "get.visible.hidden")
			}
			command(owner, `add test:flags "Brisk"`, "create.success")
			add := command(owner, "set "+id+" players @a", "set.players.success.some")
			uuid := assertBossbarAdd(t, add, "Brisk", 0, 6, 0, 0)
			if got := assertBossbarAdd(t, visible(second), "Brisk", 0, 6, 0, 0); got != uuid {
				t.Fatalf("second viewer got UUID %x, want %x", got, uuid)
			}
			outside := openChatTestPeer(t, target.addr, other)
			check := func(peer *conformance.PlayClient, packets []conformance.Packet, op byte, want ...byte) {
				t.Helper()
				var got []byte
				for _, p := range packets {
					if p.ID != event {
						continue
					}
					if len(p.Data) < 17 || !bytes.Equal(p.Data[:16], uuid[:]) || p.Data[16] != op {
						t.Fatalf("%s unexpected boss event %x", peer.Username(), p.Data)
					}
					switch op {
					case 1:
						if len(p.Data) != 17 {
							t.Fatalf("removal had trailing data %x", p.Data)
						}
						got = append(got, 0)
					case 5:
						if len(p.Data) != 18 {
							t.Fatalf("bad properties payload %x", p.Data)
						}
						got = append(got, p.Data[17])
					default:
						t.Fatalf("%s received unexpected event %x", peer.Username(), p.Data)
					}
				}
				if !slices.Equal(got, want) {
					t.Fatalf("%s op %d got %v, want %v", peer.Username(), op, got, want)
				}
			}
			check(outside, outside.InitialPackets(), 0)
			var previous byte
			set := func(masks string) {
				t.Helper()
				if target.name == "vanilla" {
					invokeNativePacket(t, port, "bossbar-flags", id, masks)
					return
				}
				for i := range len(masks) {
					mask := masks[i] - '0'
					props := server.BossbarProperties{DarkenScreen: mask&1 != 0, PlayBossMusic: mask&2 != 0, CreateWorldFog: mask&4 != 0}
					if host.SetBossbarProperties(id, props) != (previous != mask) {
						t.Fatalf("wrong change result for %d -> %d", previous, mask)
					}
					previous = mask
				}
			}
			// Transition through every mask, then set and clear all three in
			// one call. The latter changes produce three ordered updates apiece.
			set("0113267540070")
			for _, p := range []*conformance.PlayClient{owner, second} {
				check(p, visible(p), 5, 1, 3, 2, 6, 7, 5, 4, 0, 1, 3, 7, 6, 4, 0)
			}
			check(outside, visible(outside), 0)
			check(owner, command(owner, "set "+id+" visible false", "set.visible.success.hidden"), 1, 0)
			check(second, hidden(second), 1, 0)
			set("02755")
			for _, p := range []*conformance.PlayClient{owner, second, outside} {
				check(p, hidden(p), 0)
			}
			movingBorderReply(t, capturePlayCommand(t, owner, "save-all flush"), "commands.save.success")
			saved := readBossbarSave(t, target.world)["data"].(map[string]any)[id].(map[string]any)
			for _, key := range []string{"DarkenScreen", "CreateWorldFog"} {
				if saved[key] != int8(1) {
					t.Fatalf("%s missing in %v", key, saved)
				}
			}
			for _, key := range []string{"PlayBossMusic", "Visible"} {
				if _, exists := saved[key]; exists {
					t.Fatalf("unexpected %s in %v", key, saved)
				}
			}
			shown := command(owner, "set "+id+" visible true", "set.visible.success.visible")
			for _, packets := range [][]conformance.Packet{shown, visible(second)} {
				if got := assertBossbarAdd(t, packets, "Brisk", 0, 6, 0, 5); got != uuid {
					t.Fatalf("bar UUID changed from %x to %x", uuid, got)
				}
			}
			check(outside, visible(outside), 0)
			check(owner, command(owner, "remove "+id, "remove.success"), 1, 0)
			check(second, capturePlayCommand(t, second, "bossbar list", event), 1, 0)
			check(outside, capturePlayCommand(t, outside, "bossbar list", event), 0)
		})
	}
}
