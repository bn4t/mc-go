//go:build blackbox

package blackbox

import (
	"reflect"
	"testing"
)

func TestStoragePresenceLocksParity(t *testing.T) {
	withBeaconPairBB(t, "stone", func(p *beaconPairBB) {
		l := newLockProbeBB(p)
		l.title = map[string]any{"translate": "container.barrel"}
		l.kind = 2
		for _, test := range []struct {
			field string
			keys  []string
			allow []bool
		}{
			{"custom_name", []string{"stick", `stick[custom_name="Key"]`, `paper[custom_name={text:"Other",bold:true}]`, "diamond_sword"}, []bool{false, true, true, false}},
			{"max_stack_size", []string{"stick", "diamond_sword", `paper[max_stack_size=2]`}, []bool{true, true, true}},
			{"max_damage", []string{"stick", "diamond_sword", `paper[max_stack_size=1,max_damage=8]`}, []bool{false, true, true}},
			{"unbreakable", []string{"stick", `stick[unbreakable={}]`, "diamond_sword"}, []bool{false, true, false}},
		} {
			p.a.command("setblock 8 -60 8 barrel{lock:{predicates:{"+test.field+":{}}}}", "commands.setblock.success")
			want := map[string]any{"predicates": map[string]any{"minecraft:" + test.field: map[string]any{}}}
			if got := l.query(8)["lock"]; !reflect.DeepEqual(got, want) {
				p.a.t.Fatalf("%s locked with %#v, want %#v", test.field, got, want)
			}
			l.use(test.field+" empty", 0, false)
			for i, item := range test.keys {
				l.key(item)
				l.use(test.field+" "+item, 0, test.allow[i])
			}
			l.key("air")
			p.a.command("setblock 8 -60 8 stone", "commands.setblock.success")
		}
	})
}

func TestStorageKeyLimitsParity(t *testing.T) {
	withBeaconPairBB(t, "stone", func(p *beaconPairBB) {
		l := newLockProbeBB(p)
		l.title = map[string]any{"translate": "container.barrel"}
		l.kind = 2
		for _, test := range []struct {
			lock  string
			keys  []string
			allow []bool
		}{
			{"components:{max_stack_size:8}", []string{"paper", "paper[max_stack_size=8]"}, []bool{false, true}},
			{"components:{max_damage:8}", []string{"paper", "paper[max_stack_size=1,max_damage=8]"}, []bool{false, true}},
			{"components:{damage:3}", []string{"paper", "paper[damage=3]", "iron_sword[damage=3]"}, []bool{false, true, true}},
			{"predicates:{damage:{damage:3}}", []string{"paper", "paper[damage=3]", "iron_sword[damage=3]"}, []bool{false, true, true}},
			{"predicates:{damage:{durability:5}}", []string{"paper[damage=3]", "paper[max_stack_size=1,max_damage=8,damage=3]"}, []bool{false, true}},
			{"predicates:{damage:{durability:-3}}", []string{"paper", "paper[damage=3]"}, []bool{false, true}},
		} {
			p.a.command("setblock 8 -60 8 barrel{lock:{"+test.lock+"}}", "commands.setblock.success")
			l.use(test.lock+" empty", 0, false)
			for i, item := range test.keys {
				l.key(item)
				l.use(test.lock+" "+item, 0, test.allow[i])
			}
			l.key("air")
			p.a.command("setblock 8 -60 8 stone", "commands.setblock.success")
		}
	})
}
