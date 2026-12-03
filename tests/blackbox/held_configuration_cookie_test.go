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

func readCookieConfigPacket(t *testing.T, client playSession, want int32) protocol.Packet {
	t.Helper()
	for {
		p, err := client.pr.ReadPacket()
		if err != nil {
			t.Fatalf("Configuration read waiting for %#x: %v", want, err)
		}
		if p.ID == server.IDConfigKeepAliveCB {
			if len(p.Data) != 8 {
				t.Fatalf("Configuration Keep Alive body %x, want one long", p.Data)
			}
			appearanceWrite(t, client, server.IDConfigKeepAliveSB, p.Data)
		} else if p.ID != want {
			t.Fatalf("Configuration packet = %#x, want %#x", p.ID, want)
		}
		if p.ID == want {
			return p
		}
	}
}

func readConfigurationCookieRequest(t *testing.T, client playSession, key string) string {
	t.Helper()
	p := readCookieConfigPacket(t, client, server.IDConfigCookieRequest)
	r := protocol.NewPacketReader(p.Data)
	got, err := r.String()
	if err != nil || got != key || r.Remaining() != 0 {
		t.Fatalf("Configuration Cookie Request key = %q, error %v, trailing %d, want %q",
			got, err, r.Remaining(), key)
	}
	t.Logf("received Configuration Cookie Request body %x", p.Data)
	return got
}

func readConfigurationCookieStore(t *testing.T, client playSession, key string, data []byte) []byte {
	t.Helper()
	store := readCookieConfigPacket(t, client, server.IDConfigStoreCookie)
	r := protocol.NewPacketReader(store.Data)
	storedKey, err := r.String()
	if err != nil || storedKey != key {
		t.Fatalf("Configuration Store Cookie key = %q, error %v, want %q", storedKey, err, key)
	}
	size, err := r.VarInt()
	if err != nil || size != int32(len(data)) || int(size) != r.Remaining() {
		t.Fatalf("Configuration Store Cookie length = %d, error %v, remaining %d, want %d",
			size, err, r.Remaining(), len(data))
	}
	stored, err := r.Read(int(size))
	if err != nil || !bytes.Equal(stored, data) {
		t.Fatalf("Configuration Store Cookie value = %x, error %v, want %x", stored, err, data)
	}
	t.Logf("received Configuration Store Cookie body %x", store.Data)
	return stored
}

func sendConfigurationCookieResponse(t *testing.T, client playSession, key string, data []byte, present bool) {
	t.Helper()
	var body protocol.Buffer
	body.String(key)
	body.Bool(present)
	if present {
		body.VarInt(int32(len(data)))
		body.Raw(data)
	}
	appearanceWrite(t, client, server.IDConfigCookieResponse, body.Bytes())
	t.Logf("sent Configuration Cookie Response body %x", body.Bytes())
}

func TestHeldConfigurationCookieExchange(t *testing.T) {
	const key = "mcgo:held_cookie"
	var backend *server.Server
	addr := requireMcGoOnlyCfg(t, func(s *server.Server) {
		backend = s
		s.ViewDistance, s.SimulationDistance = 2, 2
		s.KeepAliveEvery = 250 * time.Millisecond
	})

	absoluteAxes := [3]bool{true, true, true}
	beginHold := func(t *testing.T, name string) (playSession, int32, [3]float64) {
		t.Helper()
		var beforePosition [3]float64
		var sawPosition bool
		client, entity := appearanceJoin(t, addr, name, appearanceSettings(0, 1), nil, func(_ int32, p protocol.Packet) {
			if p.ID == server.IDPlaySyncPos {
				_, position, known, valid := resolveSinkTeleport(p.Data, [3]float64{}, [3]bool{})
				if !valid || known != absoluteAxes {
					t.Fatalf("ordinary Play Sync Position body %x, want an absolute position", p.Data)
				}
				beforePosition = position
				sawPosition = true
			}
		})
		if !sawPosition {
			t.Fatal("ordinary Play admission did not send Sync Position")
		}
		if !backend.BeginJavaReconfiguration(name) {
			t.Fatal("failed to start Configuration hold")
		}
		appearanceReadUntil(t, client, func(p protocol.Packet) bool {
			if p.ID != server.IDPlayStartConfiguration {
				return false
			}
			if len(p.Data) != 0 {
				t.Fatalf("Start Configuration body = %x, want empty", p.Data)
			}
			return true
		})
		appearanceWrite(t, client, server.IDPlayConfigurationAcknowledgedSB, nil)
		readCookieConfigPacket(t, client, server.IDConfigKeepAliveCB)
		return client, entity, beforePosition
	}

	t.Run("resume-play", func(t *testing.T) {
		const name = "HeldCookieResume"
		uuid := offlineUUIDBlackbox(name)
		client, beforeEntity, beforePosition := beginHold(t, name)

		missing, err := backend.RequestHeldJavaCookie(uuid, key)
		if err != nil {
			t.Fatal(err)
		}
		requestedKey := readConfigurationCookieRequest(t, client, key)
		if _, err := backend.RequestHeldJavaCookie(uuid, key); !errors.Is(err, player.ErrBusy) {
			t.Fatalf("second held request error = %v, want %v", err, player.ErrBusy)
		}
		if backend.FinishJavaReconfiguration(uuid) {
			t.Fatal("Configuration return started with a pending cookie request")
		}
		readCookieConfigPacket(t, client, server.IDConfigKeepAliveCB)
		sendConfigurationCookieResponse(t, client, requestedKey, nil, false)
		if result := awaitJavaCookieResult(t, missing); result.Err != nil || result.Present || result.Data != nil {
			t.Fatalf("missing Configuration cookie result = %+v", result)
		}

		data := []byte{0x00, 0x43, 0xff, 0x19}
		if err := backend.StoreHeldJavaCookie(uuid, key, data); err != nil {
			t.Fatal(err)
		}
		present, err := backend.RequestHeldJavaCookie(uuid, key)
		if err != nil {
			t.Fatal(err)
		}
		stored := readConfigurationCookieStore(t, client, key, data)
		requestedKey = readConfigurationCookieRequest(t, client, key)
		sendConfigurationCookieResponse(t, client, requestedKey, stored, true)
		if result := awaitJavaCookieResult(t, present); result.Err != nil || !result.Present || !bytes.Equal(result.Data, data) {
			t.Fatalf("present Configuration cookie result = %+v, want %x", result, data)
		}

		if !backend.FinishJavaReconfiguration(uuid) {
			t.Fatal("failed to request Play return after the cookie result")
		}
		finish := readCookieConfigPacket(t, client, server.IDConfigFinish)
		if len(finish.Data) != 0 {
			t.Fatalf("Finish Configuration body = %x, want empty", finish.Data)
		}
		appearanceWrite(t, client, server.IDConfigFinishAck, nil)
		var entity int32
		var sawPosition, sawAttributes bool
		appearanceReadUntil(t, client, func(p protocol.Packet) bool {
			switch p.ID {
			case server.IDPlayJoinGame:
				var err error
				entity, err = protocol.NewPacketReader(p.Data).Int()
				if err != nil || entity == 0 || entity == beforeEntity {
					t.Fatalf("resumed Play entity = %d, old entity %d, error %v", entity, beforeEntity, err)
				}
				t.Logf("resumed Play Join Game with entity %d after entity %d", entity, beforeEntity)
			case server.IDPlaySyncPos:
				_, position, known, valid := resolveSinkTeleport(p.Data, [3]float64{}, [3]bool{})
				if !valid || known != absoluteAxes || entity == 0 || position != beforePosition {
					t.Fatalf("resumed Play position = %v for joined entity %d, known %v, decoded %t, want %v",
						position, entity, known, valid, beforePosition)
				}
				sawPosition = true
				t.Logf("resumed Play Sync Position %v", position)
			case server.IDPlayUpdateAttributes:
				target, err := protocol.NewPacketReader(p.Data).VarInt()
				if err != nil {
					t.Fatalf("resumed Play attributes entity: %v", err)
				}
				sawAttributes = sawAttributes || entity != 0 && target == entity
			}
			return sawPosition && sawAttributes
		})
		appearanceWrite(t, client, server.IDPlayPlayerLoadedSB, nil)
		if err := client.conn.SetDeadline(time.Now().Add(30 * time.Second)); err != nil {
			t.Fatal(err)
		}
		var ping protocol.Buffer
		ping.Long(0x5eedc0f6)
		appearanceWrite(t, client, server.IDPlayPingRequestSB, ping.Bytes())
		appearanceReadUntil(t, client, func(p protocol.Packet) bool {
			if p.ID != server.IDPlayPongResponseCB {
				return false
			}
			if !bytes.Equal(p.Data, ping.Bytes()) {
				t.Fatalf("resumed Play Pong = %x, want %x", p.Data, ping.Bytes())
			}
			t.Logf("received same-socket Play Pong body %x", p.Data)
			return true
		})
	})

	t.Run("held-disconnect", func(t *testing.T) {
		const name = "HeldCookieDrop"
		uuid := offlineUUIDBlackbox(name)
		client, _, _ := beginHold(t, name)
		pending, err := backend.RequestHeldJavaCookie(uuid, key)
		if err != nil {
			t.Fatal(err)
		}
		readConfigurationCookieRequest(t, client, key)
		if err := client.conn.Close(); err != nil {
			t.Fatal(err)
		}
		result := awaitJavaCookieResult(t, pending)
		if !errors.Is(result.Err, net.ErrClosed) || result.Present || result.Data != nil {
			t.Fatalf("held disconnect cookie result = %+v, want connection closed", result)
		}
		t.Logf("closing the held connection completed its pending request with %v", result.Err)
	})
}
