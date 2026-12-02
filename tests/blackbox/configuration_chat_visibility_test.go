package blackbox

import (
	"bytes"
	"fmt"
	"slices"
	"testing"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

const visibilitySpeaker = "VisibleSender"
const visibilityListener = "VisibilityProbe"

const visibilityActionBar = 0x57 // set_action_bar_text, protocol 776

func visibilitySettings(mode int32) []byte {
	var b protocol.Buffer
	b.String("en_us")
	b.Byte(2)
	b.VarInt(mode)
	b.Bool(true)
	b.Byte(visibilitySkin(mode))
	b.VarInt(1)
	b.Bool(false)
	b.Bool(true)
	b.VarInt(0)
	return b.Bytes()
}

func visibilitySkin(mode int32) byte {
	return byte(mode + 1)
}

func visibilityPing(t *testing.T, listener playSession, nonce int64, observe func(protocol.Packet)) {
	t.Helper()
	var body protocol.Buffer
	body.Long(nonce)
	appearanceWrite(t, listener, server.IDPlayPingRequestSB, body.Bytes())
	appearanceReadUntil(t, listener, func(p protocol.Packet) bool {
		if observe != nil {
			observe(p)
		}
		return p.ID == server.IDPlayPongResponseCB && bytes.Equal(p.Data, body.Bytes())
	})
}

func visibilityPlayerText(t *testing.T, body []byte) string {
	t.Helper()
	r := protocol.NewPacketReader(body)
	_, indexErr := r.VarInt()
	_, senderErr := r.UUID()
	_, senderIndexErr := r.VarInt()
	signed, flagErr := r.Bool()
	text, textErr := r.String()
	if indexErr != nil || senderErr != nil || senderIndexErr != nil || flagErr != nil || textErr != nil || signed {
		t.Fatalf("invalid unsigned Player Chat prefix: %x", body)
	}
	return text
}

func visibilityComponentText(t *testing.T, p protocol.Packet) string {
	t.Helper()
	r := bytes.NewReader(p.Data)
	c, err := nbt.ReadUnnamed(r)
	if err != nil {
		t.Fatalf("bad chat component: %v", err)
	}
	if p.ID == server.IDPlaySystemChatCB {
		overlay, err := r.ReadByte()
		if err != nil || overlay > 1 || r.Len() != 0 {
			t.Fatalf("bad System Chat overlay: %x", p.Data)
		}
	}
	switch c := c.(type) {
	case string:
		return c
	case map[string]any:
		text, _ := c["text"].(string)
		return text
	default:
		return ""
	}
}

func TestConfigurationChatVisibilityParity(t *testing.T) {
	tg := requireBlackboxFiles(t, map[string]string{"view-distance": "2", "simulation-distance": "2"}, map[string]string{
		"ops.json": opsJSONFor(visibilitySpeaker, visibilityListener),
	}, func(s *server.Server) {
		s.ViewDistance, s.SimulationDistance = 2, 2
	})
	defer tg.cleanup()

	for _, target := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			speaker, _ := appearanceJoin(t, target.addr, visibilitySpeaker, visibilitySettings(0), nil, nil)
			// Latest Configuration settings take effect before Play.
			listener, listenerID := appearanceJoin(t, target.addr, visibilityListener, visibilitySettings(0), visibilitySettings(1), nil)
			for i, phase := range []struct {
				name string
				mode int32
				want []string
			}{
				{"configuration-system", 1, []string{"system", "action"}},
				{"play-hidden", 2, []string{"action"}},
				{"play-full", 0, []string{"player", "disguised", "system", "action"}},
			} {
				if i != 0 {
					appearanceWrite(t, listener, server.IDPlayClientInfoSB, visibilitySettings(phase.mode))
					// Main-side command execution and direct ping can overtake the
					// settings packet. The same settings packet also changes the
					// skin mask, so wait for that actual application receipt.
					appearanceReadUntil(t, listener, func(p protocol.Packet) bool {
						fields, found := appearanceReadMetadata(t, p, listenerID)
						return found && fields.skin == int32(visibilitySkin(phase.mode))
					})
				}
				// The command's action bar also confirms commands still work
				// with every visibility setting.
				ready := "visibility-settings-" + phase.name
				sendCommand(t, listener.pw, fmt.Sprintf("title @s actionbar %q", ready))
				appearanceReadUntil(t, listener, func(p protocol.Packet) bool {
					return p.ID == visibilityActionBar && visibilityComponentText(t, p) == ready
				})

				playerText := "visibility-player-" + phase.name
				disguisedText := "visibility-disguised-" + phase.name
				systemText := "visibility-system-" + phase.name
				actionText := "visibility-action-" + phase.name
				sendFullChat(t, speaker.pw, server.IDPlayChatMessageSB, playerText)
				appearanceReadUntil(t, speaker, func(p protocol.Packet) bool {
					return p.ID == server.IDPlayPlayerChatCB && visibilityPlayerText(t, p.Data) == playerText
				})
				sendCommand(t, speaker.pw, "say "+disguisedText)
				appearanceReadUntil(t, speaker, func(p protocol.Packet) bool {
					return p.ID == 0x21 && visibilityComponentText(t, p) == disguisedText
				})
				sendCommand(t, speaker.pw, fmt.Sprintf("tellraw %s %q", visibilityListener, systemText))
				sendCommand(t, speaker.pw, fmt.Sprintf("title %s actionbar %q", visibilityListener, actionText))
				appearanceFence(t, speaker, "visibility-dispatched-"+phase.name, nil)

				var got []string
				visibilityPing(t, listener, 1201+int64(i)*2, func(p protocol.Packet) {
					switch p.ID {
					case server.IDPlayPlayerChatCB:
						if visibilityPlayerText(t, p.Data) == playerText {
							got = append(got, "player")
						}
					case 0x21: // Disguised Chat
						if visibilityComponentText(t, p) == disguisedText {
							got = append(got, "disguised")
						}
					case server.IDPlaySystemChatCB:
						if visibilityComponentText(t, p) == systemText {
							got = append(got, "system")
						}
					case visibilityActionBar:
						if visibilityComponentText(t, p) == actionText {
							got = append(got, "action")
						}
					}
				})
				t.Logf("%s selected message packets %v", phase.name, got)
				if !slices.Equal(got, phase.want) {
					t.Errorf("%s selected message packets = %v, want %v", phase.name, got, phase.want)
				}
				if phase.mode == 2 {
					visibilityCheckHiddenChat(t, listener, speaker)
				}
			}
		})
	}
}

func visibilityCheckHiddenChat(t *testing.T, listener, speaker playSession) {
	t.Helper()
	const marker = "visibility-hidden-outbound"
	sendFullChat(t, listener.pw, server.IDPlayChatMessageSB, marker)
	var notices int
	visibilityPing(t, listener, 3001, func(p protocol.Packet) {
		if p.ID != server.IDPlaySystemChatCB {
			return
		}
		r := bytes.NewReader(p.Data)
		raw, err := nbt.ReadUnnamed(r)
		if err != nil {
			t.Fatal(err)
		}
		component, _ := raw.(map[string]any)
		if component["translate"] != "chat.disabled.options" {
			return
		}
		overlay, err := r.ReadByte()
		if component["color"] != "red" || err != nil || overlay != 0 || r.Len() != 0 {
			t.Fatalf("hidden-mode notice component=%#v overlay=%d err=%v", raw, overlay, err)
		}
		notices++
	})
	var sent bool
	visibilityPing(t, speaker, 3002, func(p protocol.Packet) {
		if p.ID == server.IDPlayPlayerChatCB && visibilityPlayerText(t, p.Data) == marker {
			sent = true
		}
	})
	t.Logf("hidden outbound notice count=%d forwarded=%t", notices, sent)
	if notices != 1 || sent {
		t.Errorf("hidden outbound notice count=%d forwarded=%t, want one notice without chat relay", notices, sent)
	}
}
