package blackbox

import (
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"testing"
	"time"
)

func openCommandPeer(t *testing.T, addr, name string) playSession {
	t.Helper()
	c, pr, pw := joinPlayQuietView(t, addr, name, 2)
	t.Cleanup(func() { _ = c.Close() })
	if err := c.SetDeadline(time.Now().Add(60 * time.Second)); err != nil {
		t.Fatal(err)
	}
	peer := playSession{conn: c, pr: pr, pw: pw}
	appearanceReadUntil(t, peer, func(p protocol.Packet) bool { return p.ID == server.IDPlayJoinGame })
	awaitPlayReadyBlackbox(t, addr+" "+name, c, pr, pw)
	return peer
}

// waitForExactSayBB retains the full capture until a decoded /say message
// equals marker. Error command context, sender text and marker suffixes cannot
// complete the barrier (the shared structureSaidBB matcher pins those cases).
func waitForExactSayBB(t *testing.T, sink *chatSink, marker string, timeout time.Duration) []string {
	t.Helper()
	deadline := time.Now().Add(timeout)
	var lines []string
	for time.Now().Before(deadline) {
		lines = append(lines, sink.take()...)
		if structureSaidBB(lines, marker) {
			return lines
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("exact /say marker %q never arrived; sink health: %s", marker, sink.health())
	return lines
}
