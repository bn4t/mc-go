package server

import (
	"testing"

	"mc-go/internal/protocol"
)

func TestAdvancementInputFlags(t *testing.T) {
	s := simulationTestServer(t)
	t.Cleanup(s.Stop)
	p := placeSession(t, s, "InputFlags", .5, 160, .5)
	compile := func(keys map[string]any) advancementPlayerPredicate {
		t.Helper()
		pred, err := compileAdvancementPlayerTypePredicate(map[string]any{"input": keys})
		if err != nil {
			t.Fatal(err)
		}
		return pred
	}
	var each [7][2]advancementPlayerPredicate
	for i, k := range [...]string{"forward", "backward", "left", "right", "jump", "sneak", "sprint"} {
		each[i][0] = compile(map[string]any{k: false})
		each[i][1] = compile(map[string]any{k: true})
	}
	both := compile(map[string]any{"left": true, "right": true, "jump": false})
	all := compile(map[string]any{})
	for i := range 256 {
		flags := byte(i)
		s.handlePlayerInput(p, protocol.Packet{ID: IDPlayPlayerInputSB, Data: []byte{flags}})
		if p.lastPlayerInput != flags&0x7f || all(s, p) != advancementPredicateTrue {
			t.Fatalf("flags %x stored %x", flags, p.lastPlayerInput)
		}
		// Entity metadata can disagree with both held keys.
		p.setShiftKey(flags&0x20 == 0)
		p.sprinting = flags&0x40 == 0
		for bit, tests := range each {
			down := (flags >> bit) & 1
			if tests[down](s, p) != advancementPredicateTrue || tests[1-down](s, p) != advancementPredicateFalse {
				t.Fatalf("flags %x key %d", flags, bit)
			}
		}
		if got := both(s, p); got != advancementPredicateBool(flags&0x1c == 0x0c) {
			t.Fatalf("flags %x opposing keys %v", flags, got)
		}
	}
}

func TestAdvancementInputSchema(t *testing.T) {
	for _, raw := range []string{`[]`, `false`, `"forward"`, `{"left":"true"}`, `{"sprint":[]}`, `{"jump":{}}`} {
		if _, err := compileAdvancementPlayerTypePredicate(map[string]any{"input": advancementPredicateJSON(t, raw)}); err == nil {
			t.Errorf("accepted %s", raw)
		}
	}
}

func TestLastInputRequiresCompletePacket(t *testing.T) {
	s := simulationTestServer(t)
	t.Cleanup(s.Stop)
	for _, bad := range [][]byte{nil, {1, 2}} {
		p := placeSession(t, s, "InputBounds", .5, 160, .5)
		p.loaded.Store(false)
		apply := func(data []byte) { s.handlePlayerInput(p, protocol.Packet{ID: IDPlayPlayerInputSB, Data: data}) }
		apply([]byte{0x7f})
		if p.closing.Load() || p.sneaking || p.lastPlayerInput != 0x7f || p.moveInputX != 0 || p.moveInputZ != 0 {
			t.Fatal("before terrain receipt expected all keys and no movement or shift metadata")
		}
		apply(bad)
		if !p.closing.Load() || p.lastPlayerInput != 0x7f {
			t.Fatalf("invalid flags %x closing=%v input=%x", bad, p.closing.Load(), p.lastPlayerInput)
		}
	}
}
