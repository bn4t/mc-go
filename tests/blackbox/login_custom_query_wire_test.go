package blackbox

import (
	"bytes"
	"testing"
	"time"

	"mc-go/internal/server"
)

func TestLoginCustomQueryWireParity(t *testing.T) {
	const name = "QueryLogin"
	t.Run("vanilla", func(t *testing.T) {
		addr, debugPort, stop := startNativeLoginPacketTarget(t)
		defer stop()
		conn, reader, _ := loginStart(t, addr, name)
		defer conn.Close()
		if err := conn.SetDeadline(time.Now().Add(28 * time.Second)); err != nil {
			t.Fatal(err)
		}
		waitForWirePacket(t, reader, server.IDLoginEncryptionReq)
		invokeNativePacket(t, debugPort, "login-query", "300", "example:probe")
		p := waitForWirePacket(t, reader, server.IDLoginCustomQuery)
		if want := []byte("\xac\x02\x0dexample:probe"); !bytes.Equal(p.Data, want) {
			t.Fatalf("native Login Custom Query body %x, want %x", p.Data, want)
		}
	})
	t.Run("mc-go", func(t *testing.T) {
		port, ok := freePort()
		if !ok {
			t.Skip("loopback bind unavailable")
		}
		type answer struct {
			player  string
			payload []byte
		}
		received := make(chan answer, 4)
		addr := startMcGoCfg(t, port, func(s *server.Server) {
			s.NetworkCompressionThreshold = 0
			receive := func(name string, payload []byte) { received <- answer{name, payload} }
			queries := []server.LoginCustomQuery{
				{Channel: "example:probe", Receive: receive},
				{Channel: "example:next", Payload: []byte{0, 0xff}, Receive: receive},
			}
			if err := s.SetLoginCustomQueries(queries); err != nil {
				t.Fatal(err)
			}
			queries[1].Payload[0] = 0x99
		})
		for _, tc := range []struct {
			name, player string
			answer       []byte
			failure      string
		}{
			{"matched", name, []byte{0, 1, 0, 0xff}, ""},
			{"wrong_transaction", "QueryWrong", []byte{1, 0}, "multiplayer.disconnect.unexpected_query_response"},
			{"truncated_transaction", "QueryShort", []byte{0x80}, "disconnect.genericReason"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				conn, reader, writer := loginStart(t, addr, tc.player)
				defer conn.Close()
				assertQuery := func(want []byte) {
					t.Helper()
					p, err := reader.ReadPacket()
					if err != nil || p.ID != server.IDLoginCustomQuery || !bytes.Equal(p.Data, want) {
						t.Fatalf("Login reply %#x body %x, want Custom Query %x: %v", p.ID, p.Data, want, err)
					}
				}
				assertQuery([]byte("\x00\x0dexample:probe"))
				if err := writer.WritePacket(server.IDLoginCustomQueryAnswer, tc.answer); err != nil {
					t.Fatal(err)
				}
				if tc.failure != "" {
					p := waitForWirePacket(t, reader, server.IDLoginDisconnect)
					assertWireDisconnect(t, reader, p.Data, true, tc.failure)
					if len(received) != 0 {
						t.Fatal("rejected reply was delivered")
					}
					return
				}
				assertQuery([]byte("\x01\x0cexample:next\x00\xff"))
				if err := writer.WritePacket(server.IDLoginCustomQueryAnswer, []byte{1}); err != nil {
					t.Fatal(err)
				}
				readLoginSuccess(t, reader, writer, addr)
				for _, want := range [][]byte{tc.answer[1:], nil} {
					select {
					case a := <-received:
						if a.player != tc.player || !bytes.Equal(a.payload, want) {
							t.Fatalf("query reply for %s is %x, want %x", a.player, a.payload, want)
						}
					default:
						t.Fatal("Login completed before the query reply was delivered")
					}
				}
				if err := writer.WritePacket(server.IDLoginAcknowledged, nil); err != nil {
					t.Fatal(err)
				}
				scanConfigForKnownPacks(t, addr, reader)
			})
		}
	})
}
