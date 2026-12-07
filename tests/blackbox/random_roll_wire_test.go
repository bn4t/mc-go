//go:build blackbox

package blackbox

import (
	"bytes"
	"context"
	"encoding/binary"
	"math"
	"reflect"
	"strconv"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestRandomRollBroadcastWireParity(t *testing.T) {
	const roller, listener, hidden = "RandomRoller", "RollListener", "RollHidden"
	const witness = "roll visibility control"
	targets := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor(roller)}, func(s *server.Server) {
		s.OpsRequired = true
		s.SetOpLevel(roller, 4)
	})
	defer targets.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			actor := openChatTestPeer(t, target.addr, roller)
			defer actor.Close()
			observer := openChatTestPeer(t, target.addr, listener)
			defer observer.Close()
			quiet := openChatTestPeer(t, target.addr, hidden)
			defer quiet.Close()
			clients := []*conformance.PlayClient{actor, observer, quiet}

			for _, setup := range []struct{ command, receipt string }{
				{"team add rollers", "commands.team.add.success"},
				{"team modify rollers color gold", "commands.team.option.color.success"},
				{`team modify rollers prefix {text:"[Roll] ",italic:true}`, "commands.team.option.prefix.success"},
				{"team join rollers " + roller, "commands.team.join.success.single"},
				{"scoreboard objectives add rollpin dummy", "commands.scoreboard.objectives.add.success"},
			} {
				movingBorderReply(t, capturePlayCommand(t, actor, setup.command), setup.receipt)
			}
			checkRandomSequenceCommand(t, actor, "random reset test:roll -17 false false", "commands.random.reset.success", "test:roll")
			setRollChatVisibility(t, observer, 1)
			setRollChatVisibility(t, quiet, 2)

			rate := 20
			round := func(command string) [3]randomRollCapture {
				t.Helper()
				rate++
				for _, line := range []string{command, "tick rate " + strconv.Itoa(rate)} {
					if err := actor.Command(line); err != nil {
						t.Fatal(err)
					}
				}
				var result [3]randomRollCapture
				for i, client := range clients {
					result[i] = readRandomChatThroughTickRate(t, client, rate, witness)
				}
				return result
			}
			checkVisibility := func(expectQuiet int) {
				t.Helper()
				got := round(`tellraw @a "` + witness + `"`)
				want := [3]int{1, 1, expectQuiet}
				for i, capture := range got {
					if capture.witness != want[i] || len(capture.random) != 0 {
						t.Fatalf("%s visibility control = %#v, want %d marker packets", clients[i].Username(), capture, want[i])
					}
				}
			}
			checkRandom := func(command string, caller, watcher, muted map[string]any) {
				t.Helper()
				got := round(command)
				for i, expected := range []map[string]any{caller, watcher, muted} {
					var want []map[string]any
					if expected != nil {
						want = []map[string]any{expected}
					}
					if !reflect.DeepEqual(got[i].random, want) {
						t.Errorf("/%s to %s = %#v, want %#v", command, clients[i].Username(), got[i].random, want)
					}
				}
			}

			checkVisibility(0)
			rollerName := expectedRollName(roller, []int32{-1142654886, -1195493141, -1812885298, -695171044})
			rollerName["text"], rollerName["color"] = "", "gold"
			rollerName["extra"] = nbt.List{Elem: nbt.TagCompound, Items: []any{
				map[string]any{"italic": int8(1), "text": "[Roll] "},
				map[string]any{"": roller}, map[string]any{"": ""},
			}}
			styled := expectedRollMessage(rollerName, -39)
			checkRandom("random roll -40..80 test:roll", styled, styled, nil)
			checkRandom("random value -40..80 test:roll", map[string]any{
				"translate": "commands.random.sample.success",
				"with":      nbt.List{Elem: nbt.TagInt, Items: []any{int32(53)}},
			}, nil, nil)

			checkRandom("gamerule minecraft:send_command_feedback false", nil, nil, nil)
			listenerName := expectedRollName(listener, []int32{-312566997, 1070609136, -1468725380, 1583877502})
			rebound := expectedRollMessage(listenerName, 49)
			checkRandom("execute as "+listener+" store result score result rollpin run random roll -40..80 test:roll", rebound, rebound, nil)
			checkRandom("random value -40..80 test:roll", nil, nil, nil)
			checkRandom("gamerule minecraft:send_command_feedback true", nil, nil, nil)
			args := movingBorderReply(t, capturePlayCommand(t, actor, "scoreboard players get result rollpin"), "commands.scoreboard.players.get.success")
			if len(args) != 3 || !reflect.DeepEqual(args[1], map[string]any{"": int32(49)}) {
				t.Fatalf("stored roll result %#v, want 49", args)
			}

			setRollChatVisibility(t, quiet, 0)
			checkVisibility(1)
			unmuted := expectedRollMessage(rollerName, 56)
			checkRandom("random roll -40..80 test:roll", unmuted, unmuted, unmuted)
		})
	}
}

func setRollChatVisibility(t *testing.T, peer *conformance.PlayClient, mode int32) {
	t.Helper()
	var playerID int32
	for _, p := range peer.InitialPackets() {
		if p.ID == server.IDPlayJoinGame {
			var err error
			playerID, err = protocol.NewPacketReader(p.Data).Int()
			if err != nil {
				t.Fatal(err)
			}
			break
		}
	}
	if playerID == 0 {
		t.Fatalf("%s missed the Join Game player ID", peer.Username())
	}
	sendChatWirePacket(t, peer, server.IDPlayClientInfoSB, visibilitySettings(mode))
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	_, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool {
		fields, found := appearanceReadMetadata(t, protocol.Packet{ID: p.ID, Data: p.Data}, playerID)
		return found && fields.skin == int32(visibilitySkin(mode))
	})
	if err != nil {
		t.Fatalf("%s did not apply visibility setting %d: %v", peer.Username(), mode, err)
	}
}

func expectedRollName(name string, uuid []int32) map[string]any {
	return map[string]any{
		"text": name, "insertion": name,
		"click_event": map[string]any{"action": "suggest_command", "command": "/tell " + name + " "},
		"hover_event": map[string]any{"action": "show_entity", "id": "minecraft:player", "name": name, "uuid": uuid},
	}
}

func expectedRollMessage(name map[string]any, draw int32) map[string]any {
	return map[string]any{
		"translate": "commands.random.roll",
		"with": nbt.List{Elem: nbt.TagCompound, Items: []any{
			name, map[string]any{"": draw}, map[string]any{"": int32(-40)}, map[string]any{"": int32(80)},
		}},
	}
}

type randomRollCapture struct {
	witness int
	random  []map[string]any
}

// The issuing player's next command publishes the changed rate to every
// connection after the draw and its feedback. A Play ping can overtake it.
func readRandomChatThroughTickRate(t *testing.T, peer *conformance.PlayClient, rate int, witness string) randomRollCapture {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	var found randomRollCapture
	_, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool {
		if p.ID == server.IDPlaySystemChatCB {
			reader := bytes.NewReader(p.Data)
			value, err := nbt.ReadUnnamed(reader)
			root, _ := value.(map[string]any)
			key, _ := root["translate"].(string)
			if value == witness || root["text"] == witness || key == "commands.random.roll" || key == "commands.random.sample.success" {
				if err != nil || reader.Len() != 1 || p.Data[len(p.Data)-1] != 0 {
					t.Fatalf("%s malformed System Chat %x: %v", peer.Username(), p.Data, err)
				}
				if key != "" {
					found.random = append(found.random, root)
				} else {
					found.witness++
				}
			}
		}
		return p.ID == server.IDPlayTickingState && len(p.Data) == 5 && binary.BigEndian.Uint32(p.Data[:4]) == math.Float32bits(float32(rate))
	})
	if err != nil {
		t.Fatalf("waiting for %s tick rate %d: %v", peer.Username(), rate, err)
	}
	return found
}
