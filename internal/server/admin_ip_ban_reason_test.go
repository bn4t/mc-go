package server

import (
	"net"
	"testing"
)

func TestLegacyLoginIPBanReason(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	conn, peer := net.Pipe()
	defer conn.Close()
	defer peer.Close()

	custom := "Saved reason"
	for _, mode := range []struct {
		label    string
		protocol int32
		online   bool
	}{
		{"offline 775", 775, false},
		{"online 776", ProtocolVersion, true},
	} {
		t.Run(mode.label, func(t *testing.T) {
			ver, ok := NegotiateVersion(mode.protocol)
			if !ok {
				t.Fatalf("unsupported test protocol %d", mode.protocol)
			}
			s.OnlineMode = mode.online
			session := &Session{ver: ver, conn: conn}
			for _, reason := range []struct {
				saved *string
				want  string
			}{
				{&custom, "Saved reason"},
				{nil, ""},
			} {
				s.banMu.Lock()
				s.ipBansList = []adminIPBanEntry{{IP: sessionIP(session), Reason: reason.saved}}
				s.rebuildIPBans()
				s.banMu.Unlock()

				want := `{"translate":"multiplayer.disconnect.banned_ip.reason","with":[{"text":"` + reason.want + `"}]}`
				before, after := s.loginBanReasons(session, false)
				if before != want || after != "" {
					t.Errorf("Login reasons = %q, %q, want %q and no deferred refusal", before, after, want)
				}
			}
		})
	}
}
