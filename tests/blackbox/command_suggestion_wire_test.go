package blackbox

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestCommandSuggestionWireParity(t *testing.T) {
	const name = "SuggestWire"
	targets := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor(name)}, func(s *server.Server) {
		s.SetOpLevel(name, 4)
	})
	defer targets.cleanup()
	request := func(tx int32, text string) []byte {
		var b protocol.Buffer
		b.VarInt(tx)
		b.VarInt(int32(len(text)))
		b.Raw([]byte(text))
		return b.Bytes()
	}
	selectorBody := func(tx, start int32) []byte {
		var b protocol.Buffer
		b.VarInt(tx)
		b.VarInt(start)
		b.Raw([]byte{1, 6}) // replacement length and suggestion count
		for _, tip := range []struct{ text, key string }{
			{"@a", "allPlayers"}, {"@e", "allEntities"}, {"@n", "nearestEntity"},
			{"@p", "nearestPlayer"}, {"@r", "randomPlayer"}, {"@s", "self"},
		} {
			b.String(tip.text)
			b.Raw([]byte{1, 10, 8, 0, 9})
			b.Raw([]byte("translate"))
			key := "argument.entity.selector." + tip.key
			b.UShort(uint16(len(key)))
			b.Raw([]byte(key))
			b.Byte(0)
		}
		return b.Bytes()
	}
	const decoder = "Internal Exception: io.netty.handler.codec.DecoderException: "
	const packet = "serverbound/minecraft:command_suggestion"
	const failed = decoder + "Failed to decode packet '" + packet + "'"
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			peer := openChatTestPeer(t, target.addr, name)
			maxText := "/f" + strings.Repeat("😀", 16249)
			for _, sample := range []struct {
				name, text string
				tx         int32
				body       []byte
			}{
				{"literal", "/liST", -4, []byte{0xfc, 0xff, 0xff, 0xff, 0x0f, 1, 4, 1, 4, 'l', 'i', 's', 't', 0}},
				{"empty", "/list xyz", 17, []byte{17, 0, 0, 0}},
				{"unit_suffix", "/time add 2", 18, []byte{18, 11, 0, 3, 1, 'd', 0, 1, 's', 0, 1, 't', 0}},
				{"message_selector", "/msg @", -1, selectorBody(-1, 5)},
				{"teleport_selector", "/tp @", 0, selectorBody(0, 4)},
				{"max_utf16", maxText, 99, []byte{99, 0, 0, 0}},
			} {
				t.Run(sample.name, func(t *testing.T) {
					sendChatWirePacket(t, peer, server.IDPlayCommandSuggestionSB, request(sample.tx, sample.text))
					ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
					defer cancel()
					p, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool {
						return p.ID == server.IDPlayCommandSuggestionsCB
					})
					if err != nil || !bytes.Equal(p.Data, sample.body) {
						t.Fatalf("suggestions %x, want %x: %v", p.Data, sample.body, err)
					}
				})
			}
			for _, malformed := range []struct {
				name   string
				body   []byte
				detail string
			}{
				{"truncated", []byte{7, 0x80}, failed},
				{"too_long", request(7, maxText+"x"), failed},
				{"trailing", append(request(7, "/li"), 0), decoder +
					"java.io.IOException: Packet play/" + packet +
					" (ServerboundCommandSuggestionPacket) was larger than I expected, found 1 bytes extra whilst reading packet " + packet},
			} {
				t.Run(malformed.name, func(t *testing.T) {
					bad := openChatTestPeer(t, target.addr, "SuggestBad")
					sendChatWirePacket(t, bad, server.IDPlayCommandSuggestionSB, malformed.body)
					assertPlayControlOutcome(t, bad, malformed.detail)
				})
			}
		})
	}
}

func TestTriggerSuggestionWireParity(t *testing.T) {
	const operator, player = "TriggerAdmin", "TriggerViewer"
	targets := requireBlackboxFiles(t, map[string]string{"difficulty": "peaceful"}, map[string]string{"ops.json": opsJSONFor(operator)}, func(s *server.Server) {
		s.OpsRequired = true
		s.SetOpLevel(operator, 4)
	})
	defer targets.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			admin := openChatTestPeer(t, target.addr, operator)
			peer := openChatTestPeer(t, target.addr, player)
			for _, command := range []string{
				"scoreboard objectives add available trigger",
				"scoreboard objectives add another trigger",
				"scoreboard objectives add locked trigger",
				"scoreboard objectives add dummy dummy",
				"scoreboard players enable TriggerViewer available",
				"scoreboard players enable TriggerViewer another",
				"scoreboard players enable TriggerAdmin locked",
				"scoreboard players set TriggerViewer dummy 1",
			} {
				capturePlayCommand(t, admin, command)
			}
			assertPlainCommandSuggestion(t, peer, 0, "/trigger ", 9, 0, "another", "available")
			assertPlainCommandSuggestion(t, peer, 1, "/trigger a", 9, 1, "another", "available")
			assertPlainCommandSuggestion(t, peer, 2, "/trigger av", 9, 2, "available")
			assertPlainCommandSuggestion(t, peer, 3, "/trigger available", 0, 0)
			assertPlainCommandSuggestion(t, peer, 4, "/trigger available ", 19, 0, "add", "set")
			assertPlainCommandSuggestion(t, peer, 5, "/trigger available a", 19, 1, "add")
			assertPlainCommandSuggestion(t, peer, 6, "/trigger available add ", 0, 0)
			assertPlainCommandSuggestion(t, peer, 7, "/trigger locked ", 16, 0, "add", "set")
			assertPlainCommandSuggestion(t, peer, 8, "/trigger dummy ", 15, 0, "add", "set")
			assertPlainCommandSuggestion(t, peer, 9, "/trigger AVAILABLE ", 19, 0, "add", "set")
			assertPlainCommandSuggestion(t, peer, 10, "/trigger available set 2", 0, 0)
			capturePlayCommand(t, peer, "trigger available")
			assertPlainCommandSuggestion(t, peer, 11, "/trigger ", 9, 0, "another")
		})
	}
}

func TestTickSuggestionWireParity(t *testing.T) {
	const name = "TickSuggestProbe"
	targets := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor(name)}, func(s *server.Server) {
		s.OpsRequired = true
		s.SetOpLevel(name, 4)
	})
	defer targets.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			peer := openChatTestPeer(t, target.addr, name)
			assertPlainCommandSuggestion(t, peer, 0, "/tick ", 6, 0, "freeze", "query", "rate", "sprint", "step", "unfreeze")
			assertPlainCommandSuggestion(t, peer, 1, "/tick fr", 6, 2, "freeze")
			assertPlainCommandSuggestion(t, peer, 2, "/tick rate ", 11, 0, "20")
			assertPlainCommandSuggestion(t, peer, 3, "/tick rate 2", 11, 1, "20")
			assertPlainCommandSuggestion(t, peer, 4, "/tick rate 20", 0, 0)
			assertPlainCommandSuggestion(t, peer, 5, "/tick rate 20.", 0, 0)
			assertPlainCommandSuggestion(t, peer, 6, "/tick step ", 11, 0, "1s", "1t", "stop")
			assertPlainCommandSuggestion(t, peer, 7, "/tick step s", 11, 1, "stop")
			assertPlainCommandSuggestion(t, peer, 8, "/tick step 2", 0, 0)
			assertPlainCommandSuggestion(t, peer, 9, "/tick step 2s", 0, 0)
			assertPlainCommandSuggestion(t, peer, 10, "/tick sprint ", 13, 0, "1d", "3d", "60s", "stop")
			assertPlainCommandSuggestion(t, peer, 11, "/tick sprint 2", 0, 0)
			assertPlainCommandSuggestion(t, peer, 12, "/tick sprint -1", 0, 0)
			assertPlainCommandSuggestion(t, peer, 13, "/tick query ", 0, 0)
			capturePlayCommand(t, peer, "tick rate 12.5")
			assertPlainCommandSuggestion(t, peer, -1, "/tick rate ", 11, 0, "20")
			ordinary := openChatTestPeer(t, target.addr, "TickSuggestOther")
			assertPlainCommandSuggestion(t, ordinary, 14, "/tick ", 0, 0)
		})
	}
}

func TestTagAndBossBarSuggestionWireParity(t *testing.T) {
	const name, other = "ScopedSuggest", "ScopedOther"
	targets := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor(name)}, func(s *server.Server) {
		s.OpsRequired = true
		s.SetOpLevel(name, 4)
	})
	defer targets.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			peer := openChatTestPeer(t, target.addr, name)
			ordinary := openChatTestPeer(t, target.addr, other)
			for _, command := range []string{
				"tag @s add alpha_only", "tag " + other + " add beta_only", "tag @a add mixed_WITNESS",
				`bossbar add stone_trial "Stone"`, `bossbar add wire:alpha "Alpha"`, `bossbar add wire:beta "Beta"`,
			} {
				capturePlayCommand(t, peer, command)
			}
			var tx int32
			check := func(client *conformance.PlayClient, query string, matches ...string) {
				t.Helper()
				var start, length int32
				if len(matches) != 0 {
					start = int32(strings.LastIndexByte(query, ' ') + 1)
					length = int32(len(query)) - start
				}
				tx++
				assertPlainCommandSuggestion(t, client, tx, query, start, length, matches...)
			}
			check(peer, "/tag @s remove ", "alpha_only", "mixed_WITNESS")
			check(peer, "/tag @a remove ", "alpha_only", "beta_only", "mixed_WITNESS")
			check(peer, "/tag @a remove w", "mixed_WITNESS")
			check(peer, "/tag @a add ")
			check(peer, "/tag NoSuchPlayer remove ")
			check(peer, "/bossbar get ", "minecraft:stone_trial", "wire:alpha", "wire:beta")
			check(peer, "/bossbar set wire:a", "wire:alpha")
			check(peer, "/bossbar remove trial", "minecraft:stone_trial")
			check(peer, "/bossbar set alpha", "wire:alpha")
			check(ordinary, "/tag @a remove ")
			check(ordinary, "/bossbar get ")
			capturePlayCommand(t, peer, "tag @s remove alpha_only")
			capturePlayCommand(t, peer, "bossbar remove wire:alpha")
			check(peer, "/tag @s remove ", "mixed_WITNESS")
			check(peer, "/bossbar remove wire:", "wire:beta")
		})
	}
}

func assertPlainCommandSuggestion(t *testing.T, peer *conformance.PlayClient, tx int32, query string, start, length int32, matches ...string) {
	t.Helper()
	var request, want protocol.Buffer
	request.VarInt(tx)
	request.String(query)
	want.VarInt(tx)
	want.VarInt(start)
	want.VarInt(length)
	want.VarInt(int32(len(matches)))
	for _, match := range matches {
		want.String(match)
		want.Bool(false)
	}
	sendChatWirePacket(t, peer, server.IDPlayCommandSuggestionSB, request.Bytes())
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	p, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool {
		return p.ID == server.IDPlayCommandSuggestionsCB
	})
	if err != nil || !bytes.Equal(p.Data, want.Bytes()) {
		t.Fatalf("%q suggestions %x, want %x: %v", query, p.Data, want.Bytes(), err)
	}
}
