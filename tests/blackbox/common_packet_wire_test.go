package blackbox

import (
	"bytes"
	"errors"
	"io"
	"net"
	"syscall"
	"testing"
	"time"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestCustomPayloadAndPongParity(t *testing.T) {
	targets := requireBlackbox(t)
	defer targets.cleanup()

	payload := func(channel string, data []byte) []byte {
		var body protocol.Buffer
		body.String(channel)
		body.Raw(data)
		return body.Bytes()
	}
	cases := []struct {
		name   string
		pong   bool
		data   []byte
		accept bool
	}{
		{"missing channel", false, nil, false},
		{"invalid channel", false, payload("example:Uppercase", nil), false},
		{"unknown payload at limit", false, payload("example:channel", make([]byte, 32767)), true},
		{"unknown payload past limit", false, payload("example:channel", make([]byte, 32768)), false},
		{"missing brand", false, payload("minecraft:brand", nil), false},
		{"trailing brand data", false, payload("minecraft:brand", []byte{1, 'a', 0}), false},
		{"default namespace brand", false, payload("brand", []byte{1, 'a'}), true},
		{"explicit namespace brand", false, payload("minecraft:brand", []byte{1, 'a'}), true},
		{"empty pong", true, nil, false},
		{"four-byte pong", true, []byte{0, 0, 0, 1}, true},
		{"trailing pong data", true, []byte{0, 0, 0, 1, 0}, false},
	}
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		for _, phase := range []string{"configuration", "after_finish", "play"} {
			for _, tc := range cases {
				t.Run(target.name+"/"+phase+"/"+tc.name, func(t *testing.T) {
					var conn net.Conn
					var reader *protocol.Reader
					var writer *protocol.Writer
					id, disconnect := int32(server.IDConfigCustomPayload), int32(server.IDConfigDisconnect)
					if phase == "play" {
						conn, reader, writer = joinPlayBlackboxView(t, target.addr, "CommonWireProbe", 2)
						id, disconnect = server.IDPlayCustomPayloadSB, server.IDPlayDisconnect
						if tc.pong {
							id = server.IDPlayPongSB
						}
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
						if tc.pong {
							id = server.IDConfigPongSB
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
					} else {
						packet := waitForWirePacket(t, reader, disconnect)
						assertWireDisconnect(t, reader, packet.Data, false, "disconnect.genericReason")
					}
				})
			}
		}
	}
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
