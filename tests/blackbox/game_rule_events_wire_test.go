package blackbox

import (
	"context"
	"encoding/hex"
	"reflect"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestGameRuleClientEventsWireParity(t *testing.T) {
	const operator, viewer = "RuleEventOp", "RuleEventViewer"
	targets := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor(operator)}, func(s *server.Server) {
		s.OpsRequired = true
		s.SetOpLevel(operator, 4)
	})
	defer targets.cleanup()
	type snapshot struct {
		respawnScreen, limitedCrafting bool
	}
	joinFlags := func(t *testing.T, peer *conformance.PlayClient) snapshot {
		t.Helper()
		for _, p := range peer.InitialPackets() {
			if p.ID != server.IDPlayJoinGame {
				continue
			}
			r := protocol.NewPacketReader(p.Data)
			if _, err := r.Read(5); err != nil {
				t.Fatal(err)
			}
			count, err := r.VarInt()
			if err != nil || count <= 0 || count > 16 {
				t.Fatalf("invalid dimensions count %d: %v", count, err)
			}
			for range count {
				if _, err := r.String(); err != nil {
					t.Fatal(err)
				}
			}
			for range 3 {
				if _, err := r.VarInt(); err != nil {
					t.Fatal(err)
				}
			}
			flags, err := r.Read(3)
			if err != nil || flags[1] > 1 || flags[2] > 1 {
				t.Fatalf("invalid Join Game flags %x: %v", flags, err)
			}
			return snapshot{flags[1] == 1, flags[2] == 1}
		}
		t.Fatal("missing Join Game")
		return snapshot{}
	}
	type trace struct {
		initial, late snapshot
		operator      [][]string
		viewer        [][]string
	}
	isRuleEvent := func(p conformance.Packet) bool {
		return p.ID == server.IDPlayGameEvent && len(p.Data) != 0 && (p.Data[0] == 11 || p.Data[0] == 12)
	}
	readEvents := func(packets []conformance.Packet) []string {
		var events []string
		for _, p := range packets {
			if isRuleEvent(p) {
				events = append(events, hex.EncodeToString(p.Data))
			}
		}
		return events
	}
	run := func(t *testing.T, addr string) trace {
		t.Helper()
		actor := openChatTestPeer(t, addr, operator)
		watcher := openChatTestPeer(t, addr, viewer)
		out := trace{initial: joinFlags(t, watcher)}
		record := func(command string) {
			t.Helper()
			actorPackets := capturePlayCommand(t, actor, command, server.IDPlayGameEvent)
			watcherPackets := capturePlayCommand(t, watcher, "help list", server.IDPlayGameEvent)
			out.operator = append(out.operator, readEvents(actorPackets))
			out.viewer = append(out.viewer, readEvents(watcherPackets))
		}
		record("gamerule immediate_respawn true")
		record("gamerule limited_crafting true")
		record("gamerule immediate_respawn true")
		out.late = joinFlags(t, openChatTestPeer(t, addr, "RuleEventLate"))
		sendChatWirePacket(t, actor, server.IDPlaySetGameRuleSB, gameRuleBatch(
			[2]string{"immediate_respawn", "false"}, [2]string{"limited_crafting", "false"}))
		waitBatch := func(peer *conformance.PlayClient) []string {
			t.Helper()
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			var bodies []string
			for range 2 {
				p, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool {
					return isRuleEvent(p) || p.ID == server.IDPlayDisconnect
				})
				if err != nil || p.ID != server.IDPlayGameEvent {
					t.Fatalf("%s missed batch event: packet %#x, %v", peer.Username(), p.ID, err)
				}
				bodies = append(bodies, hex.EncodeToString(p.Data))
			}
			return bodies
		}
		out.operator = append(out.operator, waitBatch(actor))
		out.viewer = append(out.viewer, waitBatch(watcher))
		return out
	}
	var want, got trace
	t.Run("vanilla", func(t *testing.T) { want = run(t, targets.vanilla) })
	t.Run("mc-go", func(t *testing.T) { got = run(t, targets.mcgo) })
	events := [][]string{{"0b3f800000"}, {"0c3f800000"}, {"0b3f800000"}, {"0b00000000", "0c00000000"}}
	if !reflect.DeepEqual(want, trace{snapshot{true, false}, snapshot{false, true}, events, events}) {
		t.Errorf("unexpected official join flags or game events %+v", want)
	}
	if !reflect.DeepEqual(want, got) {
		t.Errorf("rule events and join flags differ\nvanilla: %+v\nmc-go: %+v", want, got)
	}
}
