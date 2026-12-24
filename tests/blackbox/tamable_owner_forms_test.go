//go:build blackbox

package blackbox

import (
	"fmt"
	"reflect"
	"testing"
)

// Check both the initial summon and a live data merge. Each live edit
// starts with an unrelated valid owner so rejection must clear that UUID.
func TestTamableOwnerFormsParity(t *testing.T) {
	runMobAirProbe(t, "ShellTame", func(p *mobAirProbe) {
		t, c := p.t, p.client
		self, ok := p.query(c.EntityID, nil)["UUID"].([]int32)
		if !ok || len(self) != 4 {
			t.Fatalf("player UUID %v", self)
		}
		other := []int32{1, 2, 3, 4}
		seed := []int32{5, 6, 7, 8}
		for i, tc := range []struct {
			value string
			owner []int32
		}{
			{`"Not_A_User"`, []int32{-1300161564, 1515208281, -1451208267, 1496307149}},
			{`"ShellTame"`, self}, {`"shelltame"`, self}, {`"ShellTAME"`, self},
			{`"12345678-abcd-1234-9876-000000000abc"`, []int32{305419896, -1412623820, -1737097216, 2748}},
			{`""`, nil},
			{`"0-0-0-0-1"`, []int32{88492890, 2100246997, -1280413578, 278654530}},
			{`"a b"`, []int32{-1331677699, -942655361, -1129386492, -1138888272}},
			{`"PleaseMakeAnException"`, nil}, {`"12345678901234567"`, nil},
			{`"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"`, nil}, {`"abcdefabcdefabcdefabcdefabcdefab"`, nil},
			{"1234", nil}, {"[1,2,3,4]", other}, {"[I;0,0,0,0]", []int32{0, 0, 0, 0}},
			{"[I;1,2,3]", nil}, {"[1b,2b,3b,4b]", other}, {"[1L,2L,3L,4L]", other},
			{`"   "`, []int32{-1267910846, -685690008, -1478406060, -1337710980}},
			{`"a:b"`, []int32{1500614328, 608187589, -1354620546, 2002045236}},
			{`"a.b"`, []int32{-1462545327, -13029373, -1467079208, -446058498}},
			{`[B;1b,2b,3b,4b]`, []int32{1, 2, 3, 4}},
			{`[L;1L,2L,3L,4L]`, []int32{1, 2, 3, 4}},
			{`[1s,2s,3s,4s]`, []int32{1, 2, 3, 4}},
			{`[-1.2d,2.6d,3.1d,-4.7d]`, []int32{-1, 2, 3, -4}},
			{`[-1.2f,2.6f,3.1f,-4.7f]`, []int32{-1, 2, 3, -4}},
			{`[1L,2L,3L,4611686018427387904L]`, []int32{1, 2, 3, 0}},
			{`[1b,2b,3b,4b,5b]`, []int32{1, 2, 3, 4}},
			{`[I;1,2,3,4,5]`, []int32{1, 2, 3, 4}},
			{`[1,2,3,"4"]`, nil},
			{`"a-a-a-a-11111111a"`, []int32{10, 655370, 655361, 286331162}},
			{`"00000000-0000-0000-0000-0"`, []int32{0, 0, 0, 0}},
			{`"0-0-0-0-000000000001"`, []int32{0, 0, 0, 1}},
			{`"abcde-abcd-abcd-abcd-1111111111111111"`, nil},
			{`"abcdef-abcd-abcd-abcd-111111111111"`, []int32{11259375, -1412584499, -1412624111, 286331153}},
			{`"😀😀😀😀😀😀😀😀"`, []int32{212788819, 1115306435, -1560832558, 261362590}},
			{`"😀😀😀😀😀😀😀😀A"`, nil},
		} {
			tag := fmt.Sprintf("ownerForm%d", i)
			target := "@e[tag=" + tag + ",limit=1]"
			cmd := fmt.Sprintf("summon nautilus 10.5 -60 .5 {NoAI:1b,Silent:1b,NoGravity:1b,Tags:[%q],Owner:%s}", tag, tc.value)
			if err := c.Command(cmd); err != nil {
				t.Fatal(err)
			}
			id := waitEntityAtBB(t, c, "nautilus", 10.5, -60, .5)
			check := func(phase string, want []int32) {
				t.Helper()
				d := p.query(id, nil)
				owner, present := d["Owner"]
				if present != (want != nil) || present && !reflect.DeepEqual(owner, want) {
					t.Fatalf("%s %s Owner=%#v want %#v", tc.value, phase, owner, want)
				}
			}
			check("summon", tc.owner)
			change := func(value string) {
				movingBorderReply(t, p.command("data merge entity "+target+" {Owner:"+value+"}"), "commands.data.entity.modified")
			}
			change("[I;5,6,7,8]")
			check("replacement", seed)
			change(tc.value)
			check("merge", tc.owner)
			p.command("tp " + target + " 30.5 -60 20.5")
		}
	})
}
