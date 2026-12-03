package server

import "testing"

func TestAdminSuggestionProtocolAndPhase(t *testing.T) {
	s := &Server{}
	for _, tc := range []struct {
		name     string
		version  Version
		state    int32
		want     int
		wantTips int
	}{
		{"latest Play", LatestVersion(), StatePlay, 6, 6},
		{"legacy Play", java775Version(), StatePlay, 0, 0},
		{"latest Configuration", LatestVersion(), StateConfiguration, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sess := &Session{server: s, ver: tc.version}
			sess.state.Store(tc.state)
			start, length, values, tips := s.suggestCompletions(sess, "/ban ")
			if start != 5 || length != 0 || len(values) != tc.want || len(tips) != tc.wantTips {
				t.Fatalf("suggestions range (%d,%d), values %v and tooltips %v", start, length, values, tips)
			}
		})
	}
}
