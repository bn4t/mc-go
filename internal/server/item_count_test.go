package server

import (
	"math"
	"mc-go/internal/world"
	"mc-go/internal/worldgen"
	"testing"
)

func applyTestModifier(tok string, st ItemStack) (ItemStack, bool) {
	ops, _, ok := parseItemModifier(tok, 1)
	if !ok {
		return st, false
	}
	result, applied, failure := ops.apply(st, modifierSource{})
	return result, applied && failure == nil
}

func TestCountModifierOperations(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	for _, tc := range []struct {
		stack    string
		amount   int32
		modifier string
		want     int32
	}{
		{"stone", 7, `{function:"set_count",count:7}`, 7},
		{"stone", 7, `{function:"minecraft:set_count",count:1.5,add:1b}`, 9},
		{"stone", 7, `{function:"set_count",count:-4.5,add:true}`, 3},
		{"stone", 7, `{function:"set_count",count:-0.5,add:256}`, 7},
		{"stone", 7, `{function:"set_count",count:2,add:0.25f}`, 9},
		{"stone", 7, `{function:"set_count",count:2147483647}`, 64},
		{"stone", 7, `{function:"set_count",count:2147483647,add:true}`, 0},
		{"stone", 7, `{function:"set_count",count:{type:'constant',value:5}}`, 5},
		{"stone", 7, `{function:"set_count",count:{min:9,max:4}}`, 9},
		{"stone", 7, `{function:"set_count",count:{type:'uniform',min:2.6,max:3.4}}`, 3},
		{"stone", 7, `{function:"set_count",count:{type:'binomial',n:5,p:1}}`, 5},
		{"egg", 4, `{function:"set_count",count:100}`, 16},
		{"stone[!max_stack_size]", 1, `{function:"set_count",count:10}`, 1},
		{"paper[max_stack_size=99,custom_data={z:1,a:2}]", 2, `{function:"set_count",count:100}`, 99},
		{"bundle[bundle_contents=['stone']]", 1, `{function:"set_count",count:0}`, 0},
		{"stone", 7, `[{function:"set_count",count:96},{function:"set_count",count:-34,add:true}]`, 62},
		{"stone", 7, `[{function:"set_count",count:-1},{function:"set_count",count:10,add:true}]`, 10},
		{"stone", 7, `[{function:"set_count",count:0},{function:"set_count",count:4}]`, 4},
		{"stone", 7, `{function:"limit_count",limit:2.5}`, 2},
		{"stone", 7, `{function:"limit_count",limit:{max:2.5}}`, 3},
		{"stone", 7, `{function:"limit_count",limit:{min:11,max:4}}`, 4},
		{"stone", 7, `{function:"limit_count",limit:{max:{type:'constant',value:5.5}}}`, 6},
		{"stone", 7, `{function:"limit_count",limit:2147483648L}`, 0},
		{"stone", 7, `[{function:"set_count",count:-1},{function:"limit_count",limit:{min:9}}]`, 9},
	} {
		st, _, ok := s.parseItemStack([]string{tc.stack}, 1)
		if !ok {
			t.Fatal(tc.stack)
		}
		st.Count = tc.amount
		want := st
		want.Count = tc.want
		if tc.want == 0 {
			want = ItemStack{}
		}
		got, applied := applyTestModifier(tc.modifier, st)
		if !applied || got != want {
			t.Errorf("%s x%d %s: got %+v applied %t, want %+v", tc.stack, tc.amount, tc.modifier, got, applied, want)
		}
	}
}

func TestCountModifierGuard(t *testing.T) {
	st := ItemStack{ID: world.ItemIDs["stone"], Count: 7}
	for _, tok := range []string{
		`{function:'set_count'}`, `{function:'set_count',count:'5'}`,
		`{function:'set_count',count:1,add:'true'}`, `{function:'set_count',count:{type:'constant'}}`,
		`{function:'limit_count'}`, `{function:'limit_count',limit:{min:'x'}}`,
		`[{function:'set_count',count:3},{function:'limit_count',limit:[]}]`,
		`{function:'set_count',count:2,conditions:[{condition:'random_chance'}]}`,
	} {
		if _, _, ok := parseItemModifier(tok, 1); ok {
			t.Errorf("accepted %s", tok)
		}
	}
	for _, tok := range []string{
		`[]`,
		`{function:'set_count',count:8,conditions:[{condition:'random_chance',chance:0.0}]}`,
		`{function:'set_count',count:8,conditions:[{condition:'killed_by_player'}]}`,
		`{function:'set_count',count:8,conditions:[{condition:'any_of',terms:[]}]}`,
	} {
		ops, _, ok := parseItemModifier(tok, 1)
		if !ok {
			t.Fatalf("rejected %s", tok)
		}
		if got, applied, failure := ops.apply(st, modifierSource{}); failure != nil || applied || got != st {
			t.Errorf("%s changed: %+v, applied %t", tok, got, applied)
		}
	}
	if got, ok := applyTestModifier(`{function:'set_count',count:42}`, ItemStack{}); ok || got != (ItemStack{}) {
		t.Fatal("created a stack from air")
	}
}

func TestNumberProviderRounding(t *testing.T) {
	c := lootFillCtx{r: worldgen.NewLegacy(6)}
	for _, tc := range []struct {
		n    float64
		want int32
	}{
		{1.49, 1}, {1.49999998, 2}, {-1.5, -1}, {0.49999997, 0}, {0.5, 1}, {-0.5, 0},
		{1e80, math.MaxInt32}, {-1e80, math.MinInt32}, {math.MaxInt32, math.MaxInt32},
	} {
		if n, ok := c.numInt(tc.n); !ok || n != tc.want {
			t.Errorf("%g: %d,%t want %d", tc.n, n, ok, tc.want)
		}
	}
	if _, ok := c.numInt(map[string]any{"type": "minecraft:uniform", "min": float64(math.MinInt32), "max": float64(math.MaxInt32)}); ok {
		t.Error("accepted an overflowing random bound")
	}
}
