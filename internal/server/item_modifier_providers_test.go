package server

import (
	"testing"

	"mc-go/internal/nbt"
	"mc-go/internal/world"
)

func TestItemNumberSources(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	src := modifierSource{server: s}
	s.storageSet("example:numbers", map[string]any{
		"fraction": float32(6.875), "wide": int64(4294967301), "many": []int32{10, 15},
		"one": nbt.List{Elem: nbt.TagInt, Items: []any{int32(19)}}, "text": "10",
	})
	s.board.mu.Lock()
	s.setScoreLocked("Fixed", "measured", 13)
	s.board.mu.Unlock()
	for _, tc := range []struct {
		provider string
		want     int32
	}{
		{"{type:'storage',storage:'example:numbers',path:'fraction'}", 6},
		{"{type:'storage',storage:'example:numbers',path:'wide'}", 5},
		{"{type:'storage',storage:'example:numbers',path:'many[]'}", 0},
		{"{type:'storage',storage:'example:numbers',path:'many[-1]'}", 15},
		{"{type:'storage',storage:'example:numbers',path:'one[]'}", 19},
		{"{type:'storage',storage:'example:numbers',path:'text'}", 0},
		{"{type:'storage',storage:'missing:source',path:'fraction'}", 0},
		{"{type:'sum',summands:[{type:'storage',storage:'example:numbers',path:'fraction'},0.25]}", 7},
		{"{type:'sum',summands:[{type:'sum',summands:[1.75,1.75]},1.625]}", 5},
		{"{type:'sum',summands:[16777216,1,-16777216]}", 0},
		{"{type:'score',score:'measured',target:{type:'fixed',name:'Fixed'},scale:0.5}", 7},
		{"{type:'score',score:'measured',target:'this'}", 0},
		{"{type:'score',score:'measured',target:'attacker'}", 0},
		{"{type:'sum',summands:[{type:'score',score:'measured',target:{type:'fixed',name:'Fixed'},scale:0.5},0.25]}", 6},
	} {
		op, _, ok := parseItemModifier("{function:'set_count',count:"+tc.provider+"}", 1)
		if !ok {
			t.Errorf("rejected %s", tc.provider)
			continue
		}
		got, applied, failure := op.apply(ItemStack{ID: world.ItemIDs["stone"], Count: 7}, src)
		if failure != nil || !applied || got.Count != tc.want {
			t.Errorf("%s got %v applied %t, want %d", tc.provider, got, applied, tc.want)
		}
	}
}

func TestItemSequenceAtomicity(t *testing.T) {
	st := ItemStack{ID: world.ItemIDs["stone"], Count: 7}
	for _, tc := range []struct {
		tok  string
		want int32
	}{
		{"{function:'sequence',functions:[{function:'set_count',count:99},{function:'set_count',add:true,count:-37}]}", 62},
		{"[{function:'sequence',functions:[{function:'set_count',count:99}]},{function:'set_count',add:true,count:-37}]", 62},
		{"{function:'sequence',functions:[{function:'set_count',count:4}],conditions:[{condition:'killed_by_player'}]}", 4},
		{"{function:'set_count',count:4,conditions:[[{condition:'survives_explosion'},{condition:'killed_by_player'}]]}", 7},
		{"{function:'set_count',count:4,conditions:[[]]}", 4},
	} {
		got, _ := applyTestModifier(tc.tok, st)
		if got.Count != tc.want {
			t.Errorf("%s count %d, want %d", tc.tok, got.Count, tc.want)
		}
	}
	for _, tok := range []string{
		"{function:'sequence',functions:[{function:'set_count',count:4},{function:'set_count'}]}",
		"{function:'sequence',functions:[[{function:'set_count',count:4}]]}",
		"{function:'set_count',count:{type:'sum',summands:[2,'bad']}}",
		"{function:'set_count',count:{type:'score',score:'p',target:'killer'}}",
		"{function:'set_count',count:{type:'storage',storage:'foo',path:'a['}}",
		"{function:'set_count',count:{type:'storage',storage:'foo',path:'a[2147483648]'}}",
	} {
		if _, _, ok := parseItemModifier(tok, 1); ok {
			t.Errorf("accepted %s", tok)
		}
	}
}
