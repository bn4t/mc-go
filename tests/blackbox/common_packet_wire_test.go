package blackbox

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net"
	"syscall"
	"testing"
	"time"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

type commonPacketCase struct {
	name             string
	configID, playID int32
	data             []byte
	accept           bool
	trailing         int
}

func TestCustomPayloadAndPongParity(t *testing.T) {

	payload := func(channel string, data []byte) []byte {
		var body protocol.Buffer
		body.String(channel)
		body.Raw(data)
		return body.Bytes()
	}
	cases := []commonPacketCase{
		{"missing channel", server.IDConfigCustomPayload, server.IDPlayCustomPayloadSB, nil, false, 0},
		{"invalid channel", server.IDConfigCustomPayload, server.IDPlayCustomPayloadSB, payload("example:Uppercase", nil), false, 0},
		{"unknown payload at limit", server.IDConfigCustomPayload, server.IDPlayCustomPayloadSB, payload("example:channel", make([]byte, 32767)), true, 0},
		{"unknown payload past limit", server.IDConfigCustomPayload, server.IDPlayCustomPayloadSB, payload("example:channel", make([]byte, 32768)), false, 0},
		{"missing brand", server.IDConfigCustomPayload, server.IDPlayCustomPayloadSB, payload("minecraft:brand", nil), false, 0},
		{"trailing brand data", server.IDConfigCustomPayload, server.IDPlayCustomPayloadSB, payload("minecraft:brand", []byte{1, 'a', 0}), false, 1},
		{"two trailing brand bytes", server.IDConfigCustomPayload, server.IDPlayCustomPayloadSB, payload("minecraft:brand", []byte{1, 'a', 0, 0}), false, 2},
		{"short brand value", server.IDConfigCustomPayload, server.IDPlayCustomPayloadSB, payload("brand", []byte{2, 'a'}), false, 0},
		{"default namespace brand", server.IDConfigCustomPayload, server.IDPlayCustomPayloadSB, payload("brand", []byte{1, 'a'}), true, 0},
		{"explicit namespace brand", server.IDConfigCustomPayload, server.IDPlayCustomPayloadSB, payload("minecraft:brand", []byte{1, 'a'}), true, 0},
		{"empty pong", server.IDConfigPongSB, server.IDPlayPongSB, nil, false, 0},
		{"three-byte pong", server.IDConfigPongSB, server.IDPlayPongSB, []byte{0, 0, 1}, false, 0},
		{"four-byte pong", server.IDConfigPongSB, server.IDPlayPongSB, []byte{0, 0, 0, 1}, true, 0},
		{"trailing pong data", server.IDConfigPongSB, server.IDPlayPongSB, []byte{0, 0, 0, 1, 0}, false, 1},
		{"two trailing pong bytes", server.IDConfigPongSB, server.IDPlayPongSB, []byte{0, 0, 0, 1, 0, 0}, false, 2},
	}
	testCommonPackets(t, cases)
}

func TestKeepAliveFramingParity(t *testing.T) {
	testCommonPackets(t, []commonPacketCase{
		{"empty keepalive reply", server.IDConfigKeepAliveSB, server.IDPlayKeepAliveSB, nil, false, 0},
		{"seven-byte keepalive reply", server.IDConfigKeepAliveSB, server.IDPlayKeepAliveSB, make([]byte, 7), false, 0},
		{"one trailing keepalive byte", server.IDConfigKeepAliveSB, server.IDPlayKeepAliveSB, make([]byte, 9), false, 1},
		{"two trailing keepalive bytes", server.IDConfigKeepAliveSB, server.IDPlayKeepAliveSB, make([]byte, 10), false, 2},
	})
}

func testCommonPackets(t *testing.T, cases []commonPacketCase) {
	t.Helper()
	targets := requireBlackbox(t)
	defer targets.cleanup()

	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		for _, phase := range []string{"configuration", "after_finish", "play"} {
			for _, tc := range cases {
				t.Run(target.name+"/"+phase+"/"+tc.name, func(t *testing.T) {
					var conn net.Conn
					var reader *protocol.Reader
					var writer *protocol.Writer
					id, disconnect := tc.configID, int32(server.IDConfigDisconnect)
					if phase == "play" {
						conn, reader, writer = joinPlayBlackboxView(t, target.addr, "CommonWireProbe", 2)
						id, disconnect = tc.playID, server.IDPlayDisconnect
					} else {
						conn, reader, writer = loginStart(t, target.addr, "CommonWireProbe")
						readLoginSuccess(t, reader, writer, target.name)
						if err := writer.WritePacket(server.IDLoginAcknowledged, nil); err != nil {
							t.Fatal(err)
						}
						scanConfigForKnownPacks(t, target.name, reader)
						if phase == "after_finish" {
							sendKnownPacks(t, writer, "26.2")
							receiveFinishConfiguration(t, reader)
						}
					}
					defer conn.Close()
					if err := conn.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
						t.Fatal(err)
					}
					if err := writer.WritePacket(id, tc.data); err != nil {
						t.Fatal(err)
					}
					if tc.accept {
						assertCommonPacketAccepted(t, phase, reader, writer)
					} else if phase == "after_finish" {
						packet, err := reader.ReadPacket()
						if !errors.Is(err, io.EOF) && !errors.Is(err, syscall.ECONNRESET) {
							t.Fatalf("want connection close after Finish, got packet %#x, %v", packet.ID, err)
						}
						switch tc.configID {
						case server.IDConfigCustomPayload, server.IDConfigPongSB, server.IDConfigKeepAliveSB, server.IDConfigResourcePackSB, server.IDConfigCustomClickAction:
							t.Logf("Configuration packet %#x rejected by connection closure after Finish: %v", tc.configID, err)
						}
					} else {
						packet := waitForWirePacket(t, reader, disconnect)
						reason := assertWireDisconnect(t, reader, packet.Data, false, "disconnect.genericReason")
						switch tc.configID {
						case server.IDConfigCustomPayload:
							assertCommonPacketDecodeDetail(t, reason, phase, "custom_payload", "ServerboundCustomPayloadPacket", tc.trailing)
						case server.IDConfigPongSB:
							assertCommonPacketDecodeDetail(t, reason, phase, "pong", "ServerboundPongPacket", tc.trailing)
						case server.IDConfigKeepAliveSB:
							assertCommonPacketDecodeDetail(t, reason, phase, "keep_alive", "ServerboundKeepAlivePacket", tc.trailing)
						case server.IDConfigResourcePackSB:
							assertCommonPacketDecodeDetail(t, reason, phase, "resource_pack", "ServerboundResourcePackPacket", tc.trailing)
						case server.IDConfigCustomClickAction:
							assertCommonPacketDecodeDetail(t, reason, phase, "custom_click_action", "ServerboundCustomClickActionPacket", tc.trailing)
						}
					}
				})
			}
		}
	}
}

func assertCommonPacketDecodeDetail(t *testing.T, reason map[string]any, phase, name, class string, extra int) {
	t.Helper()
	const decoder = "Internal Exception: io.netty.handler.codec.DecoderException: "
	packet := "serverbound/minecraft:" + name
	want := decoder + "Failed to decode packet '" + packet + "'"
	if extra > 0 {
		want = fmt.Sprintf(decoder+"java.io.IOException: Packet %s/%s (%s) was larger than I expected, found %d bytes extra whilst reading packet %s",
			phase, packet, class, extra, packet)
	}
	args, ok := reason["with"].(nbt.List)
	if len(reason) != 2 || !ok || args.Elem != nbt.TagString || len(args.Items) != 1 || args.Items[0] != want {
		t.Errorf("%s Disconnect = %#v, want one decoder detail %q", name, reason, want)
	}
	t.Logf("%s Disconnect and closure: %#v", name, reason)
}

func assertCommonPacketAccepted(t *testing.T, phase string, reader *protocol.Reader, writer *protocol.Writer) {
	t.Helper()
	switch phase {
	case "configuration":
		sendKnownPacks(t, writer, "26.2")
		waitForWirePacket(t, reader, server.IDConfigRegistryData)
	case "after_finish":
		if err := writer.WritePacket(server.IDConfigFinishAck, nil); err != nil {
			t.Fatal(err)
		}
		waitForWirePacket(t, reader, server.IDPlayJoinGame)
	case "play":
		var body protocol.Buffer
		body.String("list")
		if err := writer.WritePacket(server.IDPlayChatCommandSB, body.Bytes()); err != nil {
			t.Fatal(err)
		}
		for {
			p := waitForWirePacket(t, reader, server.IDPlaySystemChatCB)
			if bytes.Contains(p.Data, []byte("commands.list.players")) {
				return
			}
		}
	}
}
