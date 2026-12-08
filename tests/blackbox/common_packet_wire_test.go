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
}

func TestCustomPayloadAndPongParity(t *testing.T) {

	payload := func(channel string, data []byte) []byte {
		var body protocol.Buffer
		body.String(channel)
		body.Raw(data)
		return body.Bytes()
	}
	cases := []commonPacketCase{
		{"missing channel", server.IDConfigCustomPayload, server.IDPlayCustomPayloadSB, nil, false},
		{"invalid channel", server.IDConfigCustomPayload, server.IDPlayCustomPayloadSB, payload("example:Uppercase", nil), false},
		{"unknown payload at limit", server.IDConfigCustomPayload, server.IDPlayCustomPayloadSB, payload("example:channel", make([]byte, 32767)), true},
		{"unknown payload past limit", server.IDConfigCustomPayload, server.IDPlayCustomPayloadSB, payload("example:channel", make([]byte, 32768)), false},
		{"missing brand", server.IDConfigCustomPayload, server.IDPlayCustomPayloadSB, payload("minecraft:brand", nil), false},
		{"trailing brand data", server.IDConfigCustomPayload, server.IDPlayCustomPayloadSB, payload("minecraft:brand", []byte{1, 'a', 0}), false},
		{"default namespace brand", server.IDConfigCustomPayload, server.IDPlayCustomPayloadSB, payload("brand", []byte{1, 'a'}), true},
		{"explicit namespace brand", server.IDConfigCustomPayload, server.IDPlayCustomPayloadSB, payload("minecraft:brand", []byte{1, 'a'}), true},
		{"empty pong", server.IDConfigPongSB, server.IDPlayPongSB, nil, false},
		{"three-byte pong", server.IDConfigPongSB, server.IDPlayPongSB, []byte{0, 0, 1}, false},
		{"four-byte pong", server.IDConfigPongSB, server.IDPlayPongSB, []byte{0, 0, 0, 1}, true},
		{"trailing pong data", server.IDConfigPongSB, server.IDPlayPongSB, []byte{0, 0, 0, 1, 0}, false},
		{"two trailing pong bytes", server.IDConfigPongSB, server.IDPlayPongSB, []byte{0, 0, 0, 1, 0, 0}, false},
	}
	testCommonPackets(t, cases)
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
						if tc.configID == server.IDConfigPongSB {
							t.Logf("Pong rejected by connection closure after Finish: %v", err)
						}
					} else {
						packet := waitForWirePacket(t, reader, disconnect)
						reason := assertWireDisconnect(t, reader, packet.Data, false, "disconnect.genericReason")
						if tc.configID == server.IDConfigPongSB {
							assertPongDisconnectDetail(t, reason, phase, len(tc.data)-4)
						}
					}
				})
			}
		}
	}
}

func assertPongDisconnectDetail(t *testing.T, reason map[string]any, phase string, extra int) {
	t.Helper()
	const decoder = "Internal Exception: io.netty.handler.codec.DecoderException: "
	const packet = "serverbound/minecraft:pong"
	want := decoder + "Failed to decode packet '" + packet + "'"
	if extra > 0 {
		want = fmt.Sprintf(decoder+"java.io.IOException: Packet %s/"+packet+
			" (ServerboundPongPacket) was larger than I expected, found %d bytes extra whilst reading packet "+packet, phase, extra)
	}
	args, ok := reason["with"].(nbt.List)
	if len(reason) != 2 || !ok || args.Elem != nbt.TagString || len(args.Items) != 1 || args.Items[0] != want {
		t.Errorf("Pong Disconnect = %#v, want one decoder detail %q", reason, want)
	}
	t.Logf("Pong Disconnect and closure: %#v", reason)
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
