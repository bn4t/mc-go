package blackbox

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestLoginCookieRequestWireParity(t *testing.T) {
	const key, name = "example:resume", "CookieLogin"
	t.Run("vanilla", func(t *testing.T) {
		addr, debugPort, stop := startNativeLoginPacketTarget(t)
		defer stop()
		conn, reader, _ := loginStart(t, addr, name)
		defer conn.Close()
		if err := conn.SetDeadline(time.Now().Add(26 * time.Second)); err != nil {
			t.Fatal(err)
		}
		// Leave the native connection waiting for the encryption reply so its
		// outbound serializer is in Login when the fixture triggers the request.
		if request := waitForWirePacket(t, reader, 0x01); len(request.Data) == 0 {
			t.Fatal("empty Encryption Request")
		}
		invokeNativePacket(t, debugPort, "cookie-request", key)
		p := waitForWirePacket(t, reader, server.IDLoginCookieRequest)
		assertCookieRequestBody(t, p.Data, key)
	})
	t.Run("mc-go", func(t *testing.T) {
		port, ok := freePort()
		if !ok {
			t.Skip("loopback bind unavailable")
		}
		type receivedCookie struct {
			name    string
			value   []byte
			present bool
		}
		received := make(chan receivedCookie, 4)
		addr := startMcGoCfg(t, port, func(s *server.Server) {
			s.NetworkCompressionThreshold = 0
			if err := s.SetLoginCookieRequest(key, func(name string, value []byte, present bool) {
				received <- receivedCookie{name, value, present}
			}); err != nil {
				t.Fatal(err)
			}
		})
		value := []byte{0, 1, 128, 255}
		for i, tc := range []struct {
			name    string
			body    []byte
			value   []byte
			present bool
			failure string
		}{
			{"present", cookieResponseBody(key, true, value), value, true, ""},
			{"absent", cookieResponseBody(key, false, nil), nil, false, ""},
			{"wrong_key", cookieResponseBody("example:other", false, nil), nil, false, "multiplayer.disconnect.unexpected_query_response"},
			{"malformed", append(cookieResponseBody(key, false, nil), 0), nil, false, "disconnect.genericReason"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				clientName := fmt.Sprintf("%s%d", name, i)
				conn, reader, writer := loginStart(t, addr, clientName)
				defer conn.Close()
				p, err := reader.ReadPacket()
				if err != nil || p.ID != server.IDLoginCookieRequest {
					t.Fatalf("first Login reply was %#x, want Cookie Request: %v", p.ID, err)
				}
				assertCookieRequestBody(t, p.Data, key)
				if err := writer.WritePacket(server.IDLoginCookieResponse, tc.body); err != nil {
					t.Fatal(err)
				}
				if tc.failure != "" {
					p := waitForWirePacket(t, reader, server.IDLoginDisconnect)
					assertWireDisconnect(t, reader, p.Data, true, tc.failure)
					select {
					case r := <-received:
						t.Fatalf("invalid response was delivered: %+v", r)
					default:
					}
					return
				}
				readLoginSuccess(t, reader, writer, addr)
				select {
				case r := <-received:
					if r.name != clientName || r.present != tc.present || !bytes.Equal(r.value, tc.value) {
						t.Fatalf("Login cookie returned %+v", r)
					}
				default:
					t.Fatal("Login completed before the response was delivered")
				}
				if err := writer.WritePacket(server.IDLoginAcknowledged, nil); err != nil {
					t.Fatal(err)
				}
				scanConfigForKnownPacks(t, addr, reader)
			})
		}
	})
}

func startNativeLoginPacketTarget(t *testing.T) (string, int, func()) {
	t.Helper()
	jar := blackboxJar(t)
	gamePort, ok := freePort()
	if !ok {
		t.Fatal("no gameplay port")
	}
	debugPort, ok := freePort()
	if !ok || debugPort == gamePort {
		t.Fatal("no distinct debugger port")
	}
	base := os.Getenv("JAVA_TOOL_OPTIONS")
	t.Setenv("JAVA_TOOL_OPTIONS", fmt.Sprintf("%s -agentlib:jdwp=transport=dt_socket,server=y,suspend=n,address=127.0.0.1:%d", base, debugPort))
	addr, stop := startVanillaCfgFiles(t, jar, gamePort, map[string]string{"online-mode": "true"}, nil)
	t.Setenv("JAVA_TOOL_OPTIONS", base)
	return addr, debugPort, stop
}

func TestClientCookieRequestWireParity(t *testing.T) {
	const playName, configName = "CookiePlay", "CookieConfig"
	const key = "example:resume"
	var host *server.Server
	targets, debugPort := requireNativePacketTargets(t, nil, func(s *server.Server) { host = s })
	defer targets.cleanup()
	ids := server.LatestVersion().IDs
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			play := openChatTestPeer(t, target.addr, playName)
			conn, reader, writer := loginStart(t, target.addr, configName)
			defer conn.Close()
			readLoginSuccess(t, reader, writer, target.name)
			if err := writer.WritePacket(server.IDLoginAcknowledged, nil); err != nil {
				t.Fatal(err)
			}
			scanConfigForKnownPacks(t, target.name, reader)
			if err := conn.SetDeadline(time.Now().Add(27 * time.Second)); err != nil {
				t.Fatal(err)
			}
			checkConfig := func(key string) {
				t.Helper()
				p := waitForWirePacket(t, reader, ids.ConfigCookieRequest)
				assertCookieRequestBody(t, p.Data, key)
			}
			checkPlay := func(key string) {
				t.Helper()
				ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
				defer cancel()
				p, err := play.WaitPacket(ctx, func(p conformance.Packet) bool { return p.ID == ids.PlayCookieRequest })
				if err != nil {
					t.Fatal(err)
				}
				assertCookieRequestBody(t, p.Data, key)
			}
			if target.name == "vanilla" {
				invokeNativePacket(t, debugPort, "cookie-request", key)
				checkPlay(key)
				checkConfig(key)
				return
			}

			ctx, cancel := context.WithTimeout(t.Context(), 18*time.Second)
			defer cancel()
			configReply := requestTestCookie(ctx, host, configName, key)
			checkConfig(key)
			abandoned := requestTestCookie(ctx, host, configName, "example:abandoned")
			checkConfig("example:abandoned")

			playCtx, stopPlay := context.WithCancel(ctx)
			defer stopPlay()
			cancelled := requestTestCookie(playCtx, host, playName, key)
			checkPlay(key)
			stopPlay()
			if r := <-cancelled; !errors.Is(r.err, context.Canceled) {
				t.Fatalf("cancelled Play query: %+v", r)
			}
			duplicateCtx, stopDuplicate := context.WithTimeout(ctx, time.Second)
			_, _, err := host.RequestClientCookie(duplicateCtx, playName, key)
			stopDuplicate()
			if err == nil || errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("queued a duplicate query before its cancelled predecessor's wire reply: %v", err)
			}
			if err := play.SendPacket(server.IDPlayCookieResponseSB, cookieResponseBody(key, true, []byte{42})); err != nil {
				t.Fatal(err)
			}
			capturePlayCommand(t, play, "list")
			retry := requestTestCookie(ctx, host, playName, key)
			checkPlay(key)
			if err := play.SendPacket(server.IDPlayCookieResponseSB, cookieResponseBody(key, false, nil)); err != nil {
				t.Fatal(err)
			}
			if r := <-retry; r.err != nil || r.present || len(r.value) != 0 {
				t.Fatalf("absent Play cookie returned %+v", r)
			}

			sendKnownPacks(t, writer, "26.2")
			receiveFinishConfiguration(t, reader)
			if _, _, err := host.RequestClientCookie(ctx, configName, "example:late"); err == nil {
				t.Fatal("queued a Configuration cookie request after Finish")
			}
			value := []byte{0, 1, 128, 255}
			if err := writer.WritePacket(server.IDConfigCookieResponse, cookieResponseBody(key, true, value)); err != nil {
				t.Fatal(err)
			}
			if r := <-configReply; r.err != nil || !r.present || !bytes.Equal(r.value, value) {
				t.Fatalf("Configuration cookie returned %+v", r)
			}
			if err := writer.WritePacket(server.IDConfigFinishAck, nil); err != nil {
				t.Fatal(err)
			}
			joined, err := reader.ReadPacket()
			if err != nil || joined.ID != ids.PlayJoinGame {
				t.Fatalf("expected Join Game after Finish, got %#x: %v", joined.ID, err)
			}
			if r := <-abandoned; r.err == nil || errors.Is(r.err, context.DeadlineExceeded) {
				t.Fatalf("Phase transition did not retire the pending Configuration query: %+v", r)
			}
		})
	}
}

func assertCookieRequestBody(t *testing.T, body []byte, key string) {
	t.Helper()
	var want protocol.Buffer
	want.String(key)
	if !bytes.Equal(body, want.Bytes()) {
		t.Fatalf("cookie request body %x, want %x", body, want.Bytes())
	}
}

func cookieResponseBody(key string, present bool, value []byte) []byte {
	var body protocol.Buffer
	body.String(key)
	body.Bool(present)
	if present {
		body.VarInt(int32(len(value)))
		body.Raw(value)
	}
	return body.Bytes()
}

type testCookieResult struct {
	value   []byte
	present bool
	err     error
}

func requestTestCookie(ctx context.Context, host *server.Server, name, key string) <-chan testCookieResult {
	reply := make(chan testCookieResult, 1)
	go func() {
		value, present, err := host.RequestClientCookie(ctx, name, key)
		reply <- testCookieResult{value, present, err}
	}()
	return reply
}
