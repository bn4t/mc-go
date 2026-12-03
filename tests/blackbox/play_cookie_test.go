package blackbox

import (
	"bytes"
	"errors"
	"net"
	"testing"
	"time"

	"mc-go/api/player"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func awaitJavaCookieResult(t *testing.T, results <-chan server.JavaCookieResult) server.JavaCookieResult {
	t.Helper()
	deadline := time.NewTimer(20 * time.Second)
	defer deadline.Stop()
	select {
	case result, received := <-results:
		if !received {
			t.Fatal("cookie result channel closed without a result")
		}
		select {
		case _, open := <-results:
			if open {
				t.Fatal("cookie result channel delivered a second result")
			}
		case <-deadline.C:
			t.Fatal("cookie result channel stayed open")
		}
		return result
	case <-deadline.C:
		t.Fatal("timed out waiting for cookie result")
		return server.JavaCookieResult{}
	}
}

func TestPlayCookieExchange(t *testing.T) {
	const (
		name             = "CookieProbe"
		key              = "mcgo:cookie_probe"
		cookieRequestCB  = 0x15
		cookieResponseSB = 0x15
		storeCookieCB    = 0x78
	)
	var backend *server.Server
	addr := requireMcGoOnlyCfg(t, func(s *server.Server) {
		backend = s
		s.ViewDistance, s.SimulationDistance = 2, 2
	})
	client, _ := appearanceJoin(t, addr, name, appearanceSettings(0, 1), nil, nil)
	stored := make(map[string][]byte)

	storeCookie := func(data []byte) {
		t.Helper()
		if err := backend.StoreJavaCookie(name, key, data); err != nil {
			t.Fatal(err)
		}
		appearanceReadUntil(t, client, func(p protocol.Packet) bool {
			if p.ID != storeCookieCB {
				return false
			}
			r := protocol.NewPacketReader(p.Data)
			gotKey, err := r.String()
			if err != nil || gotKey != key {
				t.Fatalf("Store Cookie key = %q, error %v, want %q", gotKey, err, key)
			}
			size, err := r.VarInt()
			if err != nil || size != int32(len(data)) || int(size) != r.Remaining() {
				t.Fatalf("Store Cookie length = %d, error %v, remaining %d, want %d", size, err, r.Remaining(), len(data))
			}
			value, err := r.Read(int(size))
			if err != nil || !bytes.Equal(value, data) {
				t.Fatalf("Store Cookie value = %x, error %v, want %x", value, err, data)
			}
			stored[gotKey] = value
			t.Logf("received Play Store Cookie body %x", p.Data)
			return true
		})
	}
	requestCookie := func() <-chan server.JavaCookieResult {
		t.Helper()
		results, err := backend.RequestJavaCookie(name, key)
		if err != nil {
			t.Fatal(err)
		}
		appearanceReadUntil(t, client, func(p protocol.Packet) bool {
			if p.ID != cookieRequestCB {
				return false
			}
			r := protocol.NewPacketReader(p.Data)
			gotKey, err := r.String()
			if err != nil || gotKey != key || r.Remaining() != 0 {
				t.Fatalf("Cookie Request key = %q, error %v, trailing %d, want %q", gotKey, err, r.Remaining(), key)
			}
			t.Logf("received Play Cookie Request body %x", p.Data)
			return true
		})
		return results
	}
	respondToRequest := func(wantPresent bool, wantData []byte) {
		t.Helper()
		results := requestCookie()
		data, present := stored[key]
		var body protocol.Buffer
		body.String(key)
		body.Bool(present)
		if present {
			body.VarInt(int32(len(data)))
			body.Raw(data)
		}
		appearanceWrite(t, client, cookieResponseSB, body.Bytes())
		result := awaitJavaCookieResult(t, results)
		if result.Err != nil || result.Present != wantPresent || !bytes.Equal(result.Data, wantData) {
			t.Fatalf("cookie result = %+v, want present %t and bytes %x", result, wantPresent, wantData)
		}
		t.Logf("Play Cookie Response body %x yielded present %t and bytes %x", body.Bytes(), result.Present, result.Data)
	}

	respondToRequest(false, nil)
	value := []byte{0x00, 0x7a, 0xff, 0x15}
	storeCookie(value)
	respondToRequest(true, value)
	storeCookie(nil)
	respondToRequest(true, nil)

	var ping protocol.Buffer
	ping.Long(0x5eedc00c)
	appearanceWrite(t, client, server.IDPlayPingRequestSB, ping.Bytes())
	appearanceReadUntil(t, client, func(p protocol.Packet) bool {
		if p.ID != server.IDPlayPongResponseCB {
			return false
		}
		if !bytes.Equal(p.Data, ping.Bytes()) {
			t.Fatalf("Play Pong = %x, want %x", p.Data, ping.Bytes())
		}
		t.Logf("received Play Pong body %x", p.Data)
		return true
	})

	pending := requestCookie()
	if _, err := backend.RequestJavaCookie(name, key); !errors.Is(err, player.ErrBusy) {
		t.Fatalf("second pending request error = %v, want %v", err, player.ErrBusy)
	}
	if err := client.conn.Close(); err != nil {
		t.Fatal(err)
	}
	result := awaitJavaCookieResult(t, pending)
	if !errors.Is(result.Err, net.ErrClosed) || result.Present || result.Data != nil {
		t.Fatalf("pending result after disconnect = %+v, want connection closed", result)
	}
	t.Logf("closing the Play connection completed the pending request with %v", result.Err)
}
