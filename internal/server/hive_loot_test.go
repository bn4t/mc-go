package server

import (
	"bytes"
	"math/rand"
	"reflect"
	"testing"

	"mc-go/internal/protocol"
	"mc-go/internal/world"
)

func TestHiveLootCapture(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	d := s.dims[dimOverworld]
	s.setDayTime(6000)
	pos := world.Pos{X: 8, Y: -60, Z: 8}
	parse := func(input string) ItemStack {
		it, _, ok := s.parseItemStack([]string{input}, 1)
		if !ok {
			t.Fatal(input)
		}
		return it
	}
	tool := parse("diamond_axe[enchantments={silk_touch:1}]")
	for _, block := range []string{"bee_nest", "beehive"} {
		s.runSetblock("", []string{"8", "-60", "8", block + `[honey_level=4]{bees:[{entity_data:{id:"bee",q:21,a:2,tags:[{q:1,a:2}]},ticks_in_hive:7,min_ticks_in_hive:9},{entity_data:{id:"cow"},ticks_in_hive:4,min_ticks_in_hive:3}],flower_pos:[I;1,2,3]}`, "strict"})
		s.hiveTickStep()
		ctx := &lootCtx{block: block, tool: tool, state: d.w.GetBlock(pos), pos: pos, dim: d, hive: captureHiveLoot(d, pos), rng: rand.New(rand.NewSource(97))}
		s.runSetblock("", []string{"8", "-60", "8", "air", "strict"})
		if d.bees[pos] != 0 || d.genericBE[pos] != nil {
			t.Fatal("hive still present")
		}
		drops := rollLootDepth(ctx, "blocks/"+block, 0)
		if len(drops) != 1 {
			t.Fatalf("%s got %d drops", block, len(drops))
		}
		got := drops[0]
		want := parse(block + `[bees=[{entity_data:{id:"bee",q:21,a:2,tags:[{q:1,a:2}]},ticks_in_hive:8,min_ticks_in_hive:9},{entity_data:{id:"cow"},ticks_in_hive:5,min_ticks_in_hive:3}],block_state={honey_level:"4"}]`)
		if !samePickItem(got, want) || !reflect.DeepEqual(stackHoverComponents(got), itemNBT(want)["components"]) {
			t.Fatalf("%s drop %v want %v", block, itemNBT(got), itemNBT(want))
		}
		for _, version := range []int32{775, 776} {
			profile, _ := javaProfileFor(version)
			var a, b protocol.Buffer
			if err := profile.writeSlot(&a, got); err != nil {
				t.Fatal(err)
			}
			if err := profile.writeSlot(&b, want); err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(a.Bytes(), b.Bytes()) {
				t.Fatalf("v%d %s drop %x want %x", version, block, a.Bytes(), b.Bytes())
			}
		}
		ctx.tool = parse("diamond_axe")
		bare := rollLootDepth(ctx, "blocks/"+block, 0)
		if block == "bee_nest" && len(bare) != 0 || block == "beehive" && (len(bare) != 1 || !samePickItem(bare[0], parse(block))) {
			t.Fatalf("%s ordinary axe drops %v", block, bare)
		}
	}
}

func TestHiveHoverComponents(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	for _, raw := range []string{"bee_nest[!bees]", "beehive[!block_state]", "bee_nest[!block_state,!bees]", "stone[bees=[]]", "stone[block_state={}]", "stone[bees=[],block_state={}]", "bee_nest[bees=[],block_state={}]", `beehive[block_state={honey_level:"5"}]`} {
		it, _, ok := s.parseItemStack([]string{raw}, 1)
		if !ok {
			t.Fatal(raw)
		}
		if got, want := stackHoverComponents(it), itemNBT(it)["components"]; !reflect.DeepEqual(got, want) {
			t.Fatalf("%s hover %v saved %v", raw, got, want)
		}
	}
}
