package server

import (
	"testing"

	"mc-go/internal/world"
)

func TestItemRangePredicates(t *testing.T) {
	st := ItemStack{ID: world.ItemIDs["stone"], Count: 7}
	for _, tc := range []struct {
		value, bounds string
		pass          bool
	}{
		{"6.8", "7", true},
		{"6.8", "6", false},
		{"6", "6.8", true},
		{"2", "{min:2,max:2}", true},
		{"2", "{min:3,max:1}", false},
		{"2", "{min:2,max:1}", false},
		{"2", "{}", true},
		{"8", "{min:8.5}", false},
		{"8", "{max:7.5}", true},
		{"8", "{max:7.499}", false},
		{"{type:'sum',summands:[6.55,0.1]}", "6", true},
	} {
		tok := "{function:'set_count',count:2,conditions:[{condition:'value_check',value:" + tc.value + ",range:" + tc.bounds + "}]}"
		ops, _, ok := parseItemModifier(tok, 1)
		if !ok {
			t.Fatalf("rejected %s", tok)
		}
		want := st
		if tc.pass {
			want.Count = 2
		}
		if got, applied, failure := ops.apply(st, modifierSource{}); failure != nil || applied != tc.pass || got != want {
			t.Errorf("%s got %v applied %t, want %v applied %t", tok, got, applied, want, tc.pass)
		}
	}
}

func TestItemScoreConditionSource(t *testing.T) {
	s, _ := randSim(t)
	other := &Session{server: s}
	other.setName("Other")
	stand := &dataEntity{mob: &Entity{}}
	frame := &commandSourceFrame{actor: neutralCommandActor}
	src := modifierSource{s, neutralCommandActor}
	st := ItemStack{ID: world.ItemIDs["stone"], Count: 7}
	score := func(key string, v int32) {
		s.board.mu.Lock()
		defer s.board.mu.Unlock()
		s.setScoreLocked(key, "points", v)
	}
	score("Other", 13)
	score(stand.selHolder(), 23)
	check := func(entity *dataEntity, name, scores string, want bool) {
		t.Helper()
		frame.executor = entity
		tok := "{function:'set_count',count:2,conditions:[{condition:'entity_scores',entity:'" + name + "',scores:" + scores + "}]}"
		ops, _, ok := parseItemModifier(tok, 1)
		if !ok {
			t.Fatalf("rejected %s", tok)
		}
		s.withCommandFrame(frame, func() reply {
			got, applied, failure := ops.apply(st, src)
			expected := st
			if want {
				expected.Count = 2
			}
			if failure != nil || applied != want || got != expected {
				t.Errorf("%s got %v applied %t, want %v applied %t", tok, got, applied, expected, want)
			}
			return reply{}
		})
	}
	player := &dataEntity{sess: other}
	check(nil, "this", "{}", false)
	check(player, "this", "{}", true)
	check(player, "attacker", "{}", false)
	check(player, "this", "{points:13}", true)
	check(stand, "this", "{points:13}", false)
	check(stand, "this", "{points:23}", true)
	check(stand, "this", "{points:{min:{type:'score',score:'points',target:'this'}}}", true)
	check(player, "this", "{points:13,zero:0}", false)
	s.board.mu.Lock()
	s.setScoreLocked("Other", "zero", 0)
	s.board.mu.Unlock()
	check(player, "this", "{points:13,zero:0}", true)
	check(player, "this", "{points:13,zero:1}", false)
	check(stand, "this", "{zero:0}", false)
}
