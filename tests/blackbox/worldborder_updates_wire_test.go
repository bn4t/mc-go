package blackbox

import (
	"encoding/hex"
	"reflect"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestWorldBorderUpdatesWireParity(t *testing.T) {
	const owner, viewer = "BorderOwner", "BorderViewer"
	targets := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor(owner, viewer)}, func(s *server.Server) {
		s.OpsRequired = true
		s.SetOpLevel(owner, 4)
		s.SetOpLevel(viewer, 4)
	})
	defer targets.cleanup()
	const center, lerp, size, warningTime, warningDistance = 0x58, 0x59, 0x5a, 0x5b, 0x5c
	ids := []int32{center, lerp, size, warningTime, warningDistance}
	type update struct {
		id   int32
		body string
	}
	type exchange struct {
		owner  []update
		viewer []update
	}
	commands := []struct {
		input string
		want  []update
	}{
		{input: "worldborder center -12.5 3.25", want: []update{{center, "c029000000000000400a000000000000"}}},
		{input: "worldborder center -12.5 3.25"},
		{input: "worldborder center 2.123456789 -3.123456789", want: []update{{center, "4000fcd6e0000000c008fcd6e0000000"}}},
		{input: "worldborder center 29999984.0 -29999984.0", want: []update{{center, "417c9c3700000000c17c9c3700000000"}}},
		{input: "worldborder center 40000000.0 -40000000.0"},
		{input: "worldborder center -12.5 3.25", want: []update{{center, "c029000000000000400a000000000000"}}},
		{input: "worldborder set 256", want: []update{{size, "4070000000000000"}}},
		{input: "worldborder set 256"},
		{input: "worldborder set 512 128t", want: []update{{lerp, "407000000000000040800000000000008001"}}},
		{input: "worldborder warning time 129t", want: []update{{warningTime, "8101"}}},
		{input: "worldborder warning time 129t"},
		{input: "worldborder warning time 0t", want: []update{{warningTime, "00"}}},
		{input: "worldborder warning distance 130", want: []update{{warningDistance, "8201"}}},
		{input: "worldborder warning distance 130"},
		{input: "worldborder warning distance 0", want: []update{{warningDistance, "00"}}},
		{input: "worldborder damage buffer 6"},
		{input: "worldborder warning distance -1"},
	}
	read := func(packets []conformance.Packet) []update {
		var updates []update
		for _, p := range packets {
			if p.ID >= center && p.ID <= warningDistance {
				updates = append(updates, update{p.ID, hex.EncodeToString(p.Data)})
			}
		}
		return updates
	}
	run := func(t *testing.T, addr string) {
		t.Helper()
		actor := openChatTestPeer(t, addr, owner)
		watcher := openChatTestPeer(t, addr, viewer)
		capturePlayCommand(t, actor, "tick freeze")
		for _, c := range commands {
			actorPackets := capturePlayCommand(t, actor, c.input, ids...)
			watcherPackets := capturePlayCommand(t, watcher, "help list", ids...)
			for _, peer := range []struct {
				name    string
				packets []conformance.Packet
			}{{owner, actorPackets}, {viewer, watcherPackets}} {
				if got := read(peer.packets); !reflect.DeepEqual(got, c.want) {
					t.Errorf("%s %q border updates %+v, want %+v", peer.name, c.input, got, c.want)
				}
			}
		}
		checkRemote := func(cmd string, want exchange) {
			t.Helper()
			actorPackets := capturePlayCommand(t, actor, "execute in minecraft:the_nether "+cmd, ids...)
			accepted := false
			for _, p := range actorPackets {
				if p.ID == server.IDPlaySystemChatCB && chatKey(p.Data) == "commands.worldborder.center.success" {
					accepted = true
					break
				}
			}
			if !accepted {
				t.Fatalf("missing the Nether center command success receipt for %q", cmd)
			}
			got := exchange{
				owner:  read(actorPackets),
				viewer: read(capturePlayCommand(t, watcher, "help list", ids...)),
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("Nether update recipients for %q: got %+v, want %+v", cmd, got, want)
			}
		}
		checkRemote("run worldborder center 21.5 -15.5", exchange{})
		arrival := capturePlayCommand(t, watcher, "execute in minecraft:the_nether run tp @s 0.5 100 0.5", server.IDPlayRespawn)
		var arrived bool
		for _, p := range arrival {
			if p.ID == server.IDPlayRespawn {
				r := protocol.NewPacketReader(p.Data)
				_, typeErr := r.VarInt()
				dim, dimErr := r.String()
				arrived = typeErr == nil && dimErr == nil && dim == "minecraft:the_nether"
			}
		}
		if !arrived {
			t.Fatal("border viewer missed the Nether Respawn")
		}
		checkRemote("positioned 22.5 80 -16.5 run worldborder center ~ ~", exchange{
			viewer: []update{{center, "4036800000000000c030800000000000"}},
		})
	}
	t.Run("vanilla", func(t *testing.T) { run(t, targets.vanilla) })
	t.Run("mc-go", func(t *testing.T) { run(t, targets.mcgo) })
}
