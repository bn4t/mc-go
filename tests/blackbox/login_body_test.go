//go:build blackbox

package blackbox

import (
	"encoding/json"
	"errors"
	"io"
	"syscall"
	"testing"
	"time"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestLoginBodyFramingParity(t *testing.T) {
	jar := blackboxJar(t)
	t.Run("vanilla", func(t *testing.T) {
		port, ok := freePort()
		if !ok {
			t.Skip("loopback binds blocked")
		}
		addr, _, _ := vanillaConsole(t, jar, port, map[string]string{
			"view-distance": "2", "simulation-distance": "2",
			"network-compression-threshold": "-1",
		}, nil, "")
		checkLoginBodyFraming(t, addr, "vanilla")
	})
	t.Run("mc-go", func(t *testing.T) {
		port, ok := freePort()
		if !ok {
			t.Skip("loopback binds blocked")
		}
		addr := startMcGoCfg(t, port, func(s *server.Server) {
			s.ViewDistance, s.SimulationDistance = 2, 2
			s.NetworkCompressionThreshold = -1
		})
		checkLoginBodyFraming(t, addr, "mc-go")
	})
}

func checkLoginBodyFraming(t *testing.T, addr, brand string) {
	t.Helper()
	for _, scenario := range []struct {
		label, player string
		atAck         bool
	}{
		{label: "login-start", player: "StartBodyProbe"},
		{label: "login-acknowledged", player: "AckBodyProbe", atAck: true},
	} {
		t.Run(scenario.label, func(t *testing.T) {
			checkExtraLoginBody(t, addr, scenario.player, scenario.atAck)
			checkValidLoginBodyControl(t, addr, brand, scenario.player)
		})
	}
}

func loginBodyClient(t *testing.T, addr, name string, tail []byte) playSession {
	t.Helper()
	conn, pr, pw := client(t, addr)
	t.Cleanup(func() { _ = conn.Close() })
	if err := conn.SetDeadline(time.Now().Add(60 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := handshake(pw, server.NextLogin); err != nil {
		t.Fatal(err)
	}
	var b protocol.Buffer
	b.String(name)
	b.UUID([16]byte{})
	b.Raw(tail)
	peer := playSession{conn: conn, pr: pr, pw: pw}
	appearanceWrite(t, peer, server.IDLoginStart, b.Bytes())
	t.Logf("Login Start player=%s trailing-bytes=%x body=%x", name, tail, b.Bytes())
	return peer
}

func checkExtraLoginBody(t *testing.T, addr, name string, atAck bool) {
	t.Helper()
	extra := []byte{0}
	var tail []byte
	if !atAck {
		tail = extra
	}
	peer := loginBodyClient(t, addr, name, tail)
	defer peer.conn.Close()
	if atAck {
		checkLoginBodySuccess(t, peer, name)
		appearanceWrite(t, peer, server.IDLoginAcknowledged, extra)
		t.Logf("Login Acknowledged body=%x", extra)
		packet, err := peer.pr.ReadPacket()
		if !loginBodyPeerClosed(err) {
			t.Fatalf("nonempty Login Acknowledged got packet %#x body %x, error %v, want peer closure", packet.ID, packet.Data, err)
		}
		t.Logf("nonempty Login Acknowledged closed before a reply (%v)", err)
		return
	}

	packet, err := peer.pr.ReadPacket()
	if err != nil || packet.ID != server.IDLoginDisconnect {
		t.Fatalf("Login Start with extra byte got packet %#x body %x, error %v, want Login Disconnect", packet.ID, packet.Data, err)
	}
	r := protocol.NewPacketReader(packet.Data)
	value, err := r.String()
	var reason struct {
		Translate string   `json:"translate"`
		With      []string `json:"with"`
	}
	const diagnostic = "Internal Exception: io.netty.handler.codec.DecoderException: java.io.IOException: " +
		"Packet login/serverbound/minecraft:hello (ServerboundHelloPacket) was larger than I expected, " +
		"found 1 bytes extra whilst reading packet serverbound/minecraft:hello"
	if err != nil || r.Remaining() != 0 || json.Unmarshal([]byte(value), &reason) != nil ||
		reason.Translate != "disconnect.genericReason" || len(reason.With) != 1 || reason.With[0] != diagnostic {
		t.Fatalf("Login Start Disconnect reason %q, error %v", value, err)
	}
	t.Logf("Login Start Disconnect packet %#x component=%s body=%x", packet.ID, value, packet.Data)
	next, err := peer.pr.ReadPacket()
	if !loginBodyPeerClosed(err) {
		t.Fatalf("Login Start Disconnect was followed by packet %#x, error %v", next.ID, err)
	}
	t.Logf("Login Start peer closed after Disconnect (%v)", err)
}

func loginBodyPeerClosed(err error) bool {
	return errors.Is(err, io.EOF) || errors.Is(err, syscall.ECONNRESET)
}

func checkLoginBodySuccess(t *testing.T, peer playSession, name string) {
	t.Helper()
	packet, err := peer.pr.ReadPacket()
	if err != nil {
		t.Fatalf("Login Success for %s: %v", name, err)
	}
	if packet.ID != server.IDLoginSuccess {
		t.Fatalf("Login Success for %s got packet %#x body %x", name, packet.ID, packet.Data)
	}
	r := protocol.NewPacketReader(packet.Data)
	uuid, uuidErr := r.UUID()
	gotName, nameErr := r.String()
	properties, propertiesErr := r.VarInt()
	session, sessionErr := r.UUID()
	if uuidErr != nil || nameErr != nil || propertiesErr != nil || sessionErr != nil ||
		uuid != offlineUUIDBlackbox(name) || gotName != name || properties != 0 ||
		session == [16]byte{} || r.Remaining() != 0 {
		t.Fatalf("invalid offline Login Success for %s body %x", name, packet.Data)
	}
	t.Logf("Login Success player=%s UUID=%s", gotName, server.DashUUID(uuid))
}

func checkLoginBodyBrand(t *testing.T, packet protocol.Packet, brand string) {
	t.Helper()
	if packet.ID != server.IDConfigPluginMessageCB {
		t.Fatalf("Configuration Brand got packet %#x body %x", packet.ID, packet.Data)
	}
	r := protocol.NewPacketReader(packet.Data)
	channel, channelErr := r.String()
	got, brandErr := r.String()
	if channelErr != nil || brandErr != nil || channel != "minecraft:brand" ||
		got != brand || r.Remaining() != 0 {
		t.Fatalf("invalid Configuration Brand body %x, want brand %q", packet.Data, brand)
	}
	t.Logf("Configuration Brand %s body=%x", got, packet.Data)
}

func checkValidLoginBodyControl(t *testing.T, addr, brand, name string) {
	t.Helper()
	peer := loginBodyClient(t, addr, name, nil)
	defer peer.conn.Close()
	checkLoginBodySuccess(t, peer, name)
	appearanceWrite(t, peer, server.IDLoginAcknowledged, nil)
	packet, err := peer.pr.ReadPacket()
	if err != nil {
		t.Fatalf("valid control Configuration Brand: %v", err)
	}
	checkLoginBodyBrand(t, packet, brand)
	appearanceWrite(t, peer, server.IDConfigClientInformation, appearanceSettings(0x7f, 1))
	packet, err = readCapacityConfiguration(peer, true, nil)
	if err != nil || packet.ID != server.IDConfigFinish {
		t.Fatalf("valid control Configuration Finish got %#x body %x, error %v", packet.ID, packet.Data, err)
	}
	appearanceWrite(t, peer, server.IDConfigFinishAck, nil)
	if readCapacityPlay(t, peer, "valid login framing control") == 0 {
		t.Fatal("valid control disconnected in Play")
	}
	visibilityPing(t, peer, 9401, nil)
	t.Logf("valid control player=%s reached Play Pong", name)
}
