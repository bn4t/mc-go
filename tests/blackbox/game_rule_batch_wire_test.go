package blackbox

import (
	"bytes"
	"context"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestGameRuleBatchWireParity(t *testing.T) {
	const name, observerName, visitorName = "RuleBatchWire", "RuleBatchView", "RuleBatchGuest"
	const awardStats = 0x03
	targets := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor(name, observerName)}, func(s *server.Server) {
		s.OpsRequired = true
		s.SetOpLevel(name, 4)
		s.SetOpLevel(observerName, 4)
	})
	defer targets.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			peer := openChatTestPeer(t, target.addr, name)
			observer := openChatTestPeer(t, target.addr, observerName)
			visitor := openChatTestPeer(t, target.addr, visitorName)
			sendChatWirePacket(t, peer, server.IDPlaySetGameRuleSB, gameRuleBatch(
				[2]string{"fall_damage", "false"},
				[2]string{"minecraft:wire_unknown_rule", "true"},
				[2]string{"minecraft:random_tick_speed", "invalid"},
				[2]string{"minecraft:keep_inventory", "TRUE"},
				[2]string{"minecraft:random_tick_speed", "-1"},
				[2]string{"minecraft:random_tick_speed", "+04"},
				[2]string{"minecraft:random_tick_speed", "004"},
				[2]string{"minecraft:max_snow_accumulation_height", "9"},
				[2]string{"minecraft:max_snow_accumulation_height", "8"},
				[2]string{"minecraft:fall_damage", "'true'"},
				[2]string{"minecraft:send_command_feedback", "false"},
				[2]string{"minecraft:keep_inventory", "true"},
			))
			wantFeedback := []string{
				"commands.gamerule.setfall_damagefalse",
				"commands.gamerule.setrandom_tick_speed4",
				"commands.gamerule.setmax_snow_accumulation_height8",
				"commands.gamerule.setfall_damagetrue",
				"commands.gamerule.setsend_command_feedbackfalse",
				"commands.gamerule.setkeep_inventorytrue",
			}
			for _, op := range []*conformance.PlayClient{peer, observer} {
				got := assertGameRuleBatchValues(t, op)
				if !slices.Equal(got, wantFeedback) {
					t.Errorf("%s game-rule feedback %q, want %q", op.Username(), got, wantFeedback)
				}
			}
			sendChatWirePacket(t, visitor, server.IDPlaySetGameRuleSB, gameRuleBatch([2]string{"fall_damage", "false"}))
			// A client status statistics query is available to non-operators
			// and provides a receipt on the same packet listener.
			sendChatWirePacket(t, visitor, server.IDPlayClientStatusSB, []byte{1})
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			p, err := visitor.WaitPacket(ctx, func(p conformance.Packet) bool {
				return p.ID == awardStats || p.ID == server.IDPlayGameRuleValuesCB || p.ID == server.IDPlayDisconnect || gameRuleFeedback(p)
			})
			if err != nil || p.ID != awardStats {
				t.Fatalf("non-operator batch yielded packet %#x, body %x, error %v", p.ID, p.Data, err)
			}
			if got := assertGameRuleBatchValues(t, observer); len(got) != 0 {
				t.Errorf("non-operator batch produced feedback for the observer: %q", got)
			}

			packet := "serverbound/minecraft:set_game_rule"
			const decoder = "Internal Exception: io.netty.handler.codec.DecoderException: "
			valid := gameRuleBatch([2]string{"fall_damage", "false"})
			truncated := append([]byte{2}, valid[1:]...)
			for _, tc := range []struct {
				name string
				data []byte
				text string
			}{
				{"truncated", truncated, "Failed to decode packet '" + packet + "'"},
				{"invalid_identifier", gameRuleBatch([2]string{"fall_damage", "false"}, [2]string{"X", "true"}), "Failed to decode packet '" + packet + "'"},
				{"trailing", append(valid, 0), "java.io.IOException: Packet play/" + packet + " (ServerboundSetGameRulePacket) was larger than I expected, found 1 bytes extra whilst reading packet " + packet},
			} {
				t.Run(tc.name, func(t *testing.T) {
					_ = peer.Close()
					sender := openChatTestPeer(t, target.addr, name)
					sendChatWirePacket(t, sender, server.IDPlaySetGameRuleSB, tc.data)
					assertPlayControlOutcome(t, sender, decoder+tc.text)
					assertGameRuleBatchValues(t, observer)
				})
			}
			sendChatWirePacket(t, observer, server.IDPlaySetGameRuleSB, gameRuleBatch())
			if got := assertGameRuleBatchValues(t, observer); len(got) != 0 {
				t.Errorf("empty batch produced feedback: %q", got)
			}
		})
	}
}

func gameRuleBatch(entries ...[2]string) []byte {
	var b protocol.Buffer
	b.VarInt(int32(len(entries)))
	for _, entry := range entries {
		b.String(entry[0])
		b.String(entry[1])
	}
	return b.Bytes()
}

func gameRuleFeedback(p conformance.Packet) bool {
	return p.ID == server.IDPlaySystemChatCB && bytes.Contains(p.Data, []byte("commands.gamerule.set"))
}

func assertGameRuleBatchValues(t *testing.T, peer *conformance.PlayClient) []string {
	t.Helper()
	sendChatWirePacket(t, peer, server.IDPlayClientStatusSB, []byte{2})
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	var feedback []string
	var p conformance.Packet
	for {
		var err error
		p, err = peer.WaitPacket(ctx, func(p conformance.Packet) bool {
			return p.ID == server.IDPlayGameRuleValuesCB || p.ID == server.IDPlayDisconnect || gameRuleFeedback(p)
		})
		if err != nil || p.ID == server.IDPlayDisconnect {
			t.Fatalf("game-rule query yielded packet %#x, body %x, error %v", p.ID, p.Data, err)
		}
		if p.ID == server.IDPlayGameRuleValuesCB {
			break
		}
		feedback = append(feedback, chatTextBlackbox(t, p.Data))
	}
	r := protocol.NewPacketReader(p.Data)
	n, err := r.VarInt()
	if err != nil || n < 0 || int(n) > r.Remaining()/2 {
		t.Fatalf("invalid game-rule table count %d: %v", n, err)
	}
	values := make(map[string]string, n)
	for i := int32(0); i < n; i++ {
		key, keyErr := r.String()
		value, valueErr := r.String()
		if keyErr != nil || valueErr != nil {
			t.Fatalf("game-rule table entry %d: %v, %v", i, keyErr, valueErr)
		}
		values[key] = value
	}
	if r.Remaining() != 0 {
		t.Fatalf("game-rule table has %d trailing bytes", r.Remaining())
	}
	for key, want := range map[string]string{
		"minecraft:fall_damage":                  "true",
		"minecraft:random_tick_speed":            "4",
		"minecraft:max_snow_accumulation_height": "8",
		"minecraft:send_command_feedback":        "false",
		"minecraft:keep_inventory":               "true",
	} {
		if got := values[key]; got != want {
			t.Errorf("%s = %q, want %q", key, got, want)
		}
	}
	return feedback
}
