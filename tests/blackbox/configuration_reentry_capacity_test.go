//go:build blackbox

package blackbox

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestJavaConfigurationReentryCapacityParity(t *testing.T) {
	const actor, watcher, guest = "CapacityActor", "CapacityWatch", "CapacityGuest"
	t.Run("vanilla", func(t *testing.T) {
		jar := blackboxJar(t)
		port, ok := freePort()
		if !ok {
			t.Skip("loopback binds blocked in this environment")
		}
		t.Setenv("JAVA_TOOL_OPTIONS", strings.TrimSpace(os.Getenv("JAVA_TOOL_OPTIONS")+
			" -DMC_DEBUG_ENABLED=true -DMC_DEBUG_DEV_COMMANDS=true"))
		addr, console, _ := vanillaConsole(t, jar, port,
			map[string]string{"view-distance": "2", "simulation-distance": "2", "max-players": "2", "network-compression-threshold": "-1"},
			map[string]string{"ops.json": opsJSONFor(actor, watcher)}, "")
		runReentryCapacity(t, addr, actor, watcher, guest, func() {
			console("debugconfig config " + actor)
		}, func(uuid [16]byte) {
			console("debugconfig unconfig " + server.DashUUID(uuid))
		})
	})
	t.Run("mc-go", func(t *testing.T) {
		port, ok := freePort()
		if !ok {
			t.Skip("loopback binds blocked in this environment")
		}
		var backend *server.Server
		addr := startMcGoCfg(t, port, func(s *server.Server) {
			backend = s
			s.MaxPlayers = 2
			s.OpsRequired = true
			s.SetOpLevel(actor, 4)
			s.SetOpLevel(watcher, 4)
			s.NetworkCompressionThreshold = -1
			s.ViewDistance, s.SimulationDistance = 2, 2
			s.KeepAliveEvery = 2 * time.Second
		})
		runReentryCapacity(t, addr, actor, watcher, guest, func() {
			if !backend.BeginJavaReconfiguration(actor) {
				t.Fatal("server declined the admitted actor's configuration hold")
			}
		}, func(uuid [16]byte) {
			if !backend.FinishJavaReconfiguration(uuid) {
				t.Fatal("server declined the held UUID's return request")
			}
		})
	})
}

func runReentryCapacity(t *testing.T, addr, actorName, watcherName, guestName string, begin func(), finish func([16]byte)) {
	t.Helper()
	info := appearanceSettings(0x7f, 1)
	watcher, _ := appearanceJoin(t, addr, watcherName, info, nil, nil)
	actor, _ := appearanceJoin(t, addr, actorName, info, nil, nil)
	appearanceFence(t, actor, "capacity-actor-before", nil)
	appearanceFence(t, watcher, "capacity-watcher-before", nil)

	profile := offlineUUIDBlackbox(actorName)
	actorRow := statusSampleJSON{Name: actorName, ID: server.DashUUID(profile)}
	watcherRow := statusSampleJSON{Name: watcherName, ID: server.DashUUID(offlineUUIDBlackbox(watcherName))}
	guestRow := statusSampleJSON{Name: guestName, ID: server.DashUUID(offlineUUIDBlackbox(guestName))}
	if got := fetchStatus(t, addr).Players.Max; got != 2 {
		t.Fatalf("configured Status maximum=%d, want two", got)
	}
	checkReentryStatus(t, addr, "before", actorRow, watcherRow)
	fullGuest, full := capacityLogin(t, addr, guestName, "before/full control")
	if full != "Login" {
		_ = fullGuest.conn.Close()
		t.Fatalf("full control ended in %s, want Login Disconnect", full)
	}

	if err := actor.conn.SetDeadline(time.Now().Add(85 * time.Second)); err != nil {
		t.Fatal(err)
	}
	begin()
	appearanceReadUntil(t, actor, func(p protocol.Packet) bool {
		if p.ID != server.IDPlayStartConfiguration {
			return false
		}
		if len(p.Data) != 0 {
			t.Fatalf("Start Configuration body %x, want empty", p.Data)
		}
		return true
	})
	t.Log("actor received Start Configuration and withheld its acknowledgment")
	preAck, preAckOutcome := capacityLogin(t, addr, guestName, "before Start acknowledgment")
	if preAckOutcome != "Play" {
		t.Fatalf("before Start acknowledgment, guest ended in %s, want Play admission", preAckOutcome)
	}
	visibilityPing(t, preAck, 8100, nil)
	checkReentryStatus(t, addr, "Start pending/guest admitted", watcherRow, guestRow)
	_ = preAck.conn.Close()
	appearanceWrite(t, actor, server.IDPlayConfigurationAcknowledgedSB, nil)

	// One reader owns the actor's Configuration period and answers its
	// challenges while the main test follows the guest's normal login.
	type heldResult struct {
		packet protocol.Packet
		err    error
	}
	keepAlive := make(chan struct{}, 1)
	heldDone := make(chan heldResult, 1)
	go func() {
		packet, err := readCapacityConfiguration(actor, false, keepAlive)
		heldDone <- heldResult{packet, err}
	}()
	select {
	case <-keepAlive:
		t.Log("actor Play Start Configuration, ack and Configuration Keep Alive all received")
	case held := <-heldDone:
		t.Fatalf("held Configuration ended before its keepalive: packet %#x, error %v", held.packet.ID, held.err)
	case <-time.After(35 * time.Second):
		t.Fatal("held Configuration did not produce a keepalive")
	}
	appearanceFence(t, watcher, "capacity-watcher-held", nil)
	checkReentryStatus(t, addr, "held/before guest", watcherRow)

	guest, guestOutcome := capacityLogin(t, addr, guestName, "held guest retry")
	if guestOutcome != "Play" {
		t.Fatalf("held guest ended in %s, want Play admission", guestOutcome)
	}
	visibilityPing(t, guest, 8101, nil)
	checkReentryStatus(t, addr, "held/guest admitted", watcherRow, guestRow)
	appearanceFence(t, watcher, "capacity-watcher-before-return", nil)
	_ = guest.conn.Close()
	checkReentryStatus(t, addr, "held/guest left before Finish", watcherRow)

	finish(profile)
	held := <-heldDone
	if held.err != nil || held.packet.ID != server.IDConfigFinish {
		t.Fatalf("actor return Configuration packet %#x, error %v, want Finish", held.packet.ID, held.err)
	}
	t.Log("actor return received empty Finish Configuration and withheld its acknowledgment")
	guest, guestOutcome = capacityLogin(t, addr, guestName, "before Finish acknowledgment")
	if guestOutcome != "Play" {
		t.Fatalf("before Finish acknowledgment, guest ended in %s, want Play admission", guestOutcome)
	}
	checkReentryStatus(t, addr, "Finish pending/guest admitted", watcherRow, guestRow)
	appearanceWrite(t, actor, server.IDConfigFinishAck, nil)
	packet, err := actor.pr.ReadPacket()
	if err != nil || packet.ID != server.IDPlayDisconnect {
		t.Fatalf("actor return first Play packet %#x, error %v, want Disconnect before Join Game", packet.ID, err)
	}
	logCapacityDisconnect(t, actor, "actor return", "Play", packet)

	appearanceFence(t, watcher, "capacity-watcher-after-return", nil)
	visibilityPing(t, guest, 8102, nil)
	checkReentryStatus(t, addr, "after return refused", watcherRow, guestRow)
	_ = guest.conn.Close()
	checkReentryStatus(t, addr, "after guest cleanup", watcherRow)

	recovered, outcome := capacityLogin(t, addr, actorName, "actor fresh recovery")
	if outcome != "Play" {
		t.Fatalf("actor fresh recovery ended in %s", outcome)
	}
	actor = recovered
	checkReentryStatus(t, addr, "recovered actor and watcher", actorRow, watcherRow)
	_ = actor.conn.Close()
	checkReentryStatus(t, addr, "actor cleanup", watcherRow)
	appearanceFence(t, watcher, "capacity-watcher-cleanup", nil)
	_ = watcher.conn.Close()
	empty := waitForStatusVisibility(t, addr, func(s statusVisibilityFields) bool {
		return s.Players.Online == 0
	})
	if empty.Players.Max != 2 || empty.Players.Online != 0 {
		t.Errorf("terminal Status %d/%d, want 0/2", empty.Players.Online, empty.Players.Max)
	}
	t.Logf("terminal Status %d/%d after all clients closed", empty.Players.Online, empty.Players.Max)
}

func capacityLogin(t *testing.T, addr, name, phase string) (playSession, string) {
	t.Helper()
	return capacityLoginIntent(t, addr, name, phase, server.NextLogin)
}

func capacityLoginIntent(t *testing.T, addr, name, phase string, intent int32) (playSession, string) {
	t.Helper()
	conn, reader, writer := loginStartIntent(t, addr, name, intent)
	t.Logf("%s handshake intent=%d profile=%s", phase, intent, name)
	t.Cleanup(func() { _ = conn.Close() })
	if err := conn.SetDeadline(time.Now().Add(45 * time.Second)); err != nil {
		t.Fatal(err)
	}
	peer := playSession{conn: conn, pr: reader, pw: writer}
	packet, err := reader.ReadPacket()
	if err != nil {
		t.Fatalf("%s Login: %v", phase, err)
	}
	if packet.ID == server.IDLoginDisconnect {
		logCapacityDisconnect(t, peer, phase, "Login", packet)
		return peer, "Login"
	}
	if packet.ID != server.IDLoginSuccess {
		t.Fatalf("%s Login packet %#x before success or refusal", phase, packet.ID)
	}
	r := protocol.NewPacketReader(packet.Data)
	uuid, uuidErr := r.UUID()
	gotName, nameErr := r.String()
	properties, propertiesErr := r.VarInt()
	_, sessionErr := r.UUID()
	if uuidErr != nil || nameErr != nil || propertiesErr != nil || sessionErr != nil ||
		uuid != offlineUUIDBlackbox(name) || gotName != name || properties != 0 || r.Remaining() != 0 {
		t.Fatalf("%s invalid offline Login Success body %x", phase, packet.Data)
	}
	t.Logf("%s Login Success %s %s", phase, gotName, server.DashUUID(uuid))
	appearanceWrite(t, peer, server.IDLoginAcknowledged, nil)
	appearanceWrite(t, peer, server.IDConfigClientInformation, appearanceSettings(0x7f, 1))
	packet, err = readCapacityConfiguration(peer, true, nil)
	if err != nil {
		t.Fatalf("%s Configuration: %v", phase, err)
	}
	if packet.ID == server.IDConfigDisconnect {
		logCapacityDisconnect(t, peer, phase, "Configuration", packet)
		return peer, "Configuration"
	}
	t.Logf("%s empty Finish Configuration and client acknowledgment", phase)
	appearanceWrite(t, peer, server.IDConfigFinishAck, nil)
	if readCapacityPlay(t, peer, phase) == 0 {
		return peer, "Play Disconnect"
	}
	return peer, "Play"
}

func readCapacityConfiguration(peer playSession, negotiate bool, keepAlive chan<- struct{}) (protocol.Packet, error) {
	for {
		packet, err := peer.pr.ReadPacket()
		if err != nil {
			return protocol.Packet{}, err
		}
		switch packet.ID {
		case server.IDConfigDisconnect:
			return packet, nil
		case server.IDConfigFinish:
			if len(packet.Data) != 0 {
				return packet, fmt.Errorf("nonempty Finish Configuration body %x", packet.Data)
			}
			return packet, nil
		case server.IDConfigKeepAliveCB:
			if len(packet.Data) != 8 {
				return packet, fmt.Errorf("invalid Configuration keepalive %x", packet.Data)
			}
			if err := peer.pw.WritePacket(server.IDConfigKeepAliveSB, packet.Data); err != nil {
				return packet, err
			}
			select {
			case keepAlive <- struct{}{}:
			default:
			}
		case 0x05: // Configuration Ping in protocol 776.
			if len(packet.Data) != 4 {
				return packet, fmt.Errorf("invalid Configuration ping %x", packet.Data)
			}
			if err := peer.pw.WritePacket(server.IDConfigPongSB, packet.Data); err != nil {
				return packet, err
			}
		case server.IDConfigKnownPacksCB:
			if !negotiate {
				return packet, fmt.Errorf("unexpected Known Packs negotiation in held Configuration")
			}
			if err := peer.pw.WritePacket(server.IDConfigKnownPacks, []byte{0}); err != nil {
				return packet, err
			}
		}
	}
}

func readCapacityPlay(t *testing.T, peer playSession, phase string) int32 {
	t.Helper()
	var id int32
	var synchronized bool
	for {
		packet, err := peer.pr.ReadPacket()
		if err != nil {
			t.Fatalf("%s Play: %v", phase, err)
		}
		switch packet.ID {
		case server.IDPlayJoinGame:
			id, err = protocol.NewPacketReader(packet.Data).Int()
			if err != nil || id <= 0 {
				t.Fatalf("%s invalid Join Game body %x", phase, packet.Data)
			}
		case server.IDPlaySyncPos:
			teleportID, err := protocol.NewPacketReader(packet.Data).VarInt()
			if err != nil {
				t.Fatal(err)
			}
			appearanceWrite(t, peer, server.IDPlayTeleportConfirmSB, protocol.AppendVarInt(nil, teleportID))
			synchronized = true
		case server.IDPlayUpdateAttributes:
			eid, err := protocol.NewPacketReader(packet.Data).VarInt()
			if err == nil && eid == id && id != 0 && synchronized {
				appearanceWrite(t, peer, server.IDPlayPlayerLoadedSB, nil)
				t.Logf("%s Play Join Game entity %d, position confirmation and terrain loaded", phase, id)
				return id
			}
		case server.IDPlayDisconnect:
			logCapacityDisconnect(t, peer, phase, "Play", packet)
			return 0
		default:
			answerLiveness(t, peer, packet)
		}
	}
}

func logCapacityDisconnect(t *testing.T, peer playSession, context, phase string, packet protocol.Packet) {
	t.Helper()
	var reason any
	if phase == "Login" {
		r := protocol.NewPacketReader(packet.Data)
		value, err := r.String()
		if err != nil || r.Remaining() != 0 || json.Unmarshal([]byte(value), &reason) != nil {
			t.Fatalf("%s invalid Login Disconnect body %x", context, packet.Data)
		}
	} else {
		r := bytes.NewReader(packet.Data)
		var err error
		reason, err = nbt.ReadUnnamed(r)
		if err != nil || r.Len() != 0 {
			t.Fatalf("%s invalid %s Disconnect body %x: %v", context, phase, packet.Data, err)
		}
	}
	component, ok := reason.(map[string]any)
	if !ok || component["translate"] != "multiplayer.disconnect.server_full" {
		t.Fatalf("%s %s Disconnect reason %#v, want multiplayer.disconnect.server_full", context, phase, reason)
	}
	next, err := peer.pr.ReadPacket()
	if !errors.Is(err, io.EOF) && !errors.Is(err, syscall.ECONNRESET) {
		t.Fatalf("%s %s Disconnect did not close: next packet %#x, error %v", context, phase, next.ID, err)
	}
	t.Logf("%s %s Disconnect packet %#x reason %#v followed by closure", context, phase, packet.ID, reason)
}
