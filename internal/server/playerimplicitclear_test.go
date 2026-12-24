package server

import "testing"

func TestImplicitClearUsesExecutor(t *testing.T) {
	s, _ := randSim(t)
	other := &Session{server: s, ver: LatestVersion(), sendCh: make(chan sendPkt, 1), done: make(chan struct{})}
	other.setName("Other")
	frame := &commandSourceFrame{actor: "Caller"}
	check := func(want string) {
		t.Helper()
		r := s.runClear("Caller", nil)
		key := r.comp.translate
		if key == "" && len(r.comp.extra) == 1 {
			key = r.comp.extra[0].translate
		}
		if r.fail != nil || key != want {
			t.Fatalf("clear result %#v want%s", r, want)
		}
	}
	s.withCommandFrame(frame, func() reply { check("permissions.requires.player"); return reply{} })
	frame.executor = &dataEntity{mob: &Entity{}}
	s.withCommandFrame(frame, func() reply { check("permissions.requires.player"); return reply{} })
	frame.executor = &dataEntity{sess: other}
	s.withCommandFrame(frame, func() reply { check("clear.failed.single"); return reply{} })
	if other.invState.Load() != 1 || len(other.sendCh) != 1 {
		t.Fatal("clear miss did not refresh the executor's crafting result")
	}
}
