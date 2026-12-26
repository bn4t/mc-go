package server

import (
	"math"
	"testing"

	"mc-go/internal/world"
)

func TestCommandContainerLockRules(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	s.configItemTags = map[string][]string{"demo:keys": {"minecraft:stick"}}
	parse := func(input string) ItemStack {
		t.Helper()
		stack, _, ok := s.parseItemStack([]string{input}, 1)
		if !ok {
			t.Fatalf("rejected %s", input)
		}
		return stack
	}
	box := parse(`barrel[lock={items:"#demo:keys",count:{min:2,max:4},components:{custom_name:"Key"}},container_loot={loot_table:"stash",seed:-1.9d}]`)
	key := ItemStack{ID: world.ItemIDs["stick"], Count: 2, Name: "Key"}
	for _, stack := range []ItemStack{box, itemFromNBT(itemNBT(box))} {
		if stack.LootTable != "minecraft:stash" || stack.LootSeed != -1 {
			t.Fatalf("loot %+v", itemNBT(stack))
		}
		lock := containerLock(stack.ContainerLock.compound())
		if lock["items"] != "#demo:keys" || !lock.matches(s, key) {
			t.Fatalf("lost valid key: %v", lock)
		}
		single, wrong, other := key, key, key
		single.Count = 1
		wrong.Name = "Other"
		other.ID = world.ItemIDs["paper"]
		if lock.matches(s, single) || lock.matches(s, wrong) || lock.matches(s, other) {
			t.Fatalf("lost a predicate: %v", lock)
		}
	}
	outer := parse(`barrel[container=[{slot:233,item:{id:"chest",components:{lock:{items:"#demo:keys"}}}}]]`)
	child := outer.containedAt(233)
	if child.ContainerLock.compound()["items"] != "#demo:keys" {
		t.Fatal("nested pack tag lost")
	}
	plain := parse(`barrel[!lock,!container_loot]`)
	if plain.ContainerLock != "" || plain.LootTable != "" {
		t.Fatal("unexpected component after removal")
	}
	if parse(`barrel[container_loot={loot_table:"stash",seed:1e30f}]`).LootSeed != math.MaxInt64 {
		t.Error("positive seed overflow")
	}
	if parse(`barrel[container_loot={loot_table:"stash",seed:-1e30d}]`).LootSeed != math.MinInt64 {
		t.Error("negative seed overflow")
	}
	for _, input := range []string{
		`barrel[lock={items:"#minecraft:planks"}]`,
		`barrel[lock={items:["stick","unknown"]}]`,
		`barrel[lock={count:{min:2,max:1}}]`,
		`barrel[lock={predicates:{damage:{damage:{min:2,max:1}}}}]`,
		`barrel[lock={components:{max_stack_size:0}}]`,
		`barrel[lock={components:{damage:-1}}]`,
		`barrel[lock={components:{unknown:1}}]`,
		`barrel[!lock,lock={}]`,
		`barrel[!container_loot,container_loot={loot_table:"demo:stash"}]`,
		`barrel[container_loot={loot_table:"demo:stash",seed:"x"}]`,
	} {
		if _, _, ok := s.parseItemStack([]string{input}, 1); ok {
			t.Errorf("accepted %s", input)
		}
	}
}
