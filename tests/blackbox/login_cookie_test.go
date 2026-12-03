package blackbox

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"testing"
	"time"

	"mc-go/api/player"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func readLoginCookieRequest(t *testing.T, pr *protocol.Reader, key string) string {
	t.Helper()
	p, err := pr.ReadPacket()
	if err != nil || p.ID != server.IDLoginCookieRequest {
		t.Fatalf("Login packet = %#x, error %v, want Cookie Request", p.ID, err)
	}
	r := protocol.NewPacketReader(p.Data)
	got, err := r.String()
	if err != nil || got != key || r.Remaining() != 0 {
		t.Fatalf("Login Cookie Request key = %q, error %v, trailing %d, want %q",
			got, err, r.Remaining(), key)
	}
	t.Logf("received pre-compression Login Cookie Request body %x", p.Data)
	return got
}

func TestLoginCookieExchange(t *testing.T) {
	const key = "mcgo:login_cookie"
	type selection struct {
		profile player.Profile
		id      player.ID
		receipt <-chan server.JavaCookieResult
	}
	selections := make(chan selection, 2)
	addr := requireMcGoOnlyCfg(t, func(s *server.Server) {
		s.ViewDistance, s.SimulationDistance = 2, 2
		s.NetworkCompressionThreshold = 0
		s.SelectLoginJavaCookie = func(profile player.Profile, id player.ID, receipt <-chan server.JavaCookieResult) (string, bool) {
			selections <- selection{profile: profile, id: id, receipt: receipt}
			return key, true
		}
	})
	seen := make(map[player.ID]bool)
	for _, scenario := range []struct {
		name string
		data []byte
	}{
		{name: "LoginCookAbsent"},
		{name: "LoginCookPresent", data: []byte{0x00, 0x4c, 0xff, 0x35}},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			conn, pr, pw := loginStart(t, addr, scenario.name)
			t.Cleanup(func() { _ = conn.Close() })
			if err := conn.SetDeadline(time.Now().Add(90 * time.Second)); err != nil {
				t.Fatal(err)
			}
			requested := readLoginCookieRequest(t, pr, key)
			var selected selection
			select {
			case selected = <-selections:
			default:
				t.Fatal("Login Request had no corresponding selection")
			}
			wantProfile := player.Profile{Name: scenario.name, UUID: offlineUUIDBlackbox(scenario.name)}
			if selected.profile != wantProfile || selected.id == (player.ID{}) || seen[selected.id] {
				t.Fatalf("Login selection = %v with admission %x, want %v and a fresh admission",
					selected.profile, selected.id, wantProfile)
			}
			seen[selected.id] = true

			var response protocol.Buffer
			response.String(requested)
			response.Bool(scenario.data != nil)
			if scenario.data != nil {
				response.VarInt(int32(len(scenario.data)))
				response.Raw(scenario.data)
			}
			client := playSession{conn: conn, pr: pr, pw: pw}
			appearanceWrite(t, client, server.IDLoginCookieResponse, response.Bytes())
			result := awaitJavaCookieResult(t, selected.receipt)
			if result.Err != nil || result.Present != (scenario.data != nil) || !bytes.Equal(result.Data, scenario.data) {
				t.Fatalf("Login cookie result = %+v, want present %t and bytes %x", result, scenario.data != nil, scenario.data)
			}
			t.Logf("Login Cookie Response body %x yielded present %t and bytes %x", response.Bytes(), result.Present, result.Data)

			compression, err := pr.ReadPacket()
			if err != nil || compression.ID != server.IDLoginSetCompression {
				t.Fatalf("post-cookie Login packet = %#x, error %v, want Set Compression", compression.ID, err)
			}
			r := protocol.NewPacketReader(compression.Data)
			threshold, err := r.VarInt()
			if err != nil || threshold != 0 || r.Remaining() != 0 {
				t.Fatalf("Set Compression threshold = %d, error %v, trailing %d", threshold, err, r.Remaining())
			}
			pr.SetThreshold(threshold)
			pw.SetThreshold(threshold)
			uuid, name := readLoginSuccess(t, pr, pw, addr)
			if (player.Profile{Name: name, UUID: uuid}) != wantProfile {
				t.Fatalf("Login Success = %s %x, want %v", name, uuid, wantProfile)
			}
			t.Logf("received Login Success for %s %x after Set Compression threshold %d", name, uuid, threshold)
			finishPlayLogin(t, addr, pr, pw, 2)
			appearanceReadUntil(t, client, func(p protocol.Packet) bool {
				if p.ID != server.IDPlayJoinGame {
					return false
				}
				id, err := protocol.NewPacketReader(p.Data).Int()
				if err != nil || id == 0 {
					t.Fatalf("Play Join Game entity = %d, error %v", id, err)
				}
				t.Logf("received same-socket Play Join Game entity %d", id)
				return true
			})
			awaitPlayReadyBlackbox(t, "Login cookie Play admission", conn, pr, pw)
		})
	}
}

func TestLoginCookieDeadline(t *testing.T) {
	const key = "mcgo:login_cookie_timeout"
	receipts := make(chan (<-chan server.JavaCookieResult), 1)
	var backend *server.Server
	addr := requireMcGoOnlyCfg(t, func(s *server.Server) {
		backend = s
		s.ViewDistance, s.SimulationDistance = 2, 2
		s.KeepAliveTimeout = 2 * time.Second
		s.SelectLoginJavaCookie = func(_ player.Profile, _ player.ID, receipt <-chan server.JavaCookieResult) (string, bool) {
			receipts <- receipt
			return key, true
		}
	})
	conn, pr, _ := loginStart(t, addr, "LoginCookWait")
	t.Cleanup(func() { _ = conn.Close() })
	if err := conn.SetDeadline(time.Now().Add(10 * time.Second)); err != nil {
		t.Fatal(err)
	}
	readLoginCookieRequest(t, pr, key)
	if count := backend.OnlineCount(); count != 1 {
		t.Fatalf("pending Login reserved %d places, want 1", count)
	}
	p, err := pr.ReadPacket()
	if err != nil || p.ID != server.IDLoginDisconnect {
		t.Fatalf("timed-out Login packet = %#x, error %v, want Login Disconnect", p.ID, err)
	}
	var reason struct {
		Translate string `json:"translate"`
	}
	r := protocol.NewPacketReader(p.Data)
	text, err := r.String()
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(text), &reason); err != nil || reason.Translate != "disconnect.timeout" || r.Remaining() != 0 {
		t.Fatalf("Login Disconnect reason = %q, error %v, trailing %d", text, err, r.Remaining())
	}
	if p, err := pr.ReadPacket(); !errors.Is(err, io.EOF) {
		t.Fatalf("after Login Disconnect got %#x, error %v, want EOF", p.ID, err)
	}
	if count := backend.OnlineCount(); count != 0 {
		t.Fatalf("timed-out Login left %d reservations", count)
	}
	select {
	case receipt := <-receipts:
		result := awaitJavaCookieResult(t, receipt)
		if !errors.Is(result.Err, context.DeadlineExceeded) || result.Present || result.Data != nil {
			t.Fatalf("Login cookie timeout result = %+v, want deadline exceeded", result)
		}
		t.Logf("received Login Disconnect %s, EOF, released reservation and result %v", reason.Translate, result.Err)
	default:
		t.Fatal("missing Login cookie deadline receipt")
	}
}
