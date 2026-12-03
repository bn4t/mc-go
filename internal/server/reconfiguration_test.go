package server

import (
	"net"
	"testing"
	"time"

	"mc-go/api/event"
)

func TestJavaReconfigurationHeldDisconnectPreservesState(t *testing.T) {
	const name = "ConfigCancel"
	s := New("unused")
	s.ViewDistance, s.SimulationDistance = 2, 2
	s.KeepAliveEvery = time.Second
	t.Cleanup(s.Stop)
	leaves, stopLeaves := s.Bus().Subscribe(event.TopicPlayerLeave, 4)
	defer stopLeaves()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skipf("loopback binds blocked: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() { _ = s.Serve(ln) }()

	conn, reader, writer := joinRuntimeJava(t, ln, name)
	var oldEntity int32
	s.simulationAction(func() {
		sess := s.findSessionByName(name)
		oldEntity = sess.entityID.Load()
		sess.xpLevel = 11
	})
	if oldEntity == 0 || !s.BeginJavaReconfiguration(name) {
		t.Fatal("expected the fresh Play connection to enter Configuration")
	}
	for {
		packet, err := reader.ReadPacket()
		if err != nil {
			t.Fatal(err)
		}
		if packet.ID == IDPlayStartConfiguration {
			break
		}
	}
	if err := writer.WritePacket(IDPlayConfigurationAcknowledgedSB, nil); err != nil {
		t.Fatal(err)
	}
	held, err := reader.ReadPacket()
	if err != nil || held.ID != IDConfigKeepAliveCB || len(held.Data) != 8 {
		t.Fatalf("held Configuration keepalive: %#x, %v", held.ID, err)
	}
	if got := s.OnlineCount(); got != 0 {
		t.Errorf("acknowledged Configuration hold retained %d reservations", got)
	}
	if err := writer.WritePacket(IDConfigKeepAliveSB, held.Data); err != nil {
		t.Fatal(err)
	}
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}
	waitPlayerConnections(t, s)

	if got := s.OnlineCount(); got != 0 {
		t.Errorf("held disconnect left %d reservations", got)
	}
	if entity := s.entityByID(oldEntity); entity != nil {
		t.Errorf("held disconnect left old entity %d", oldEntity)
	}
	if got := len(leaves); got != 1 {
		t.Errorf("hold and disconnect emitted %d removals, want one", got)
	}
	s.savedPlayersMu.Lock()
	saved := s.savedPlayers[name]
	s.savedPlayersMu.Unlock()
	if saved.UUID != offlineUUID(name) || saved.XPLevel != 11 {
		t.Errorf("held disconnect persisted UUID %s and XP level %d", DashUUID(saved.UUID), saved.XPLevel)
	}
}
