package server

import (
	"slices"
	"testing"

	"mc-go/internal/world"
)

func TestBeaconPaymentCapacity(t *testing.T) {
	spec := containerSpecs["beacon"]
	gold := ItemStack{ID: world.ItemIDs["gold_ingot"], Count: 1}
	iron := ItemStack{ID: world.ItemIDs["iron_ingot"], Count: 1}
	stone := ItemStack{ID: world.ItemIDs["stone"], Count: 1}
	for _, click := range []struct {
		name  string
		apply func(ItemStack, ItemStack, *containerSpec, int) (ItemStack, ItemStack)
	}{{"left", clickLeft}, {"right", clickRight}} {
		t.Run(click.name, func(t *testing.T) {
			check := func(in, old, carried, placed ItemStack) {
				t.Helper()
				cursor, slot := click.apply(in, old, spec, beaconPayment)
				if cursor != carried || slot != placed {
					t.Fatalf("incoming %v on %v gave cursor %v payment %v, want %v and %v", in, old, cursor, slot, carried, placed)
				}
			}
			check(iron.withCount(5), ItemStack{}, iron.withCount(4), iron)
			check(iron.withCount(4), iron, iron.withCount(4), iron)
			check(gold.withCount(2), iron, gold.withCount(2), iron)
			check(stone, iron, stone, iron)
			check(gold, iron, iron, gold)
			check(ItemStack{}, gold, gold, ItemStack{})
		})
	}
}

func TestBeaconQuickMoveDestinations(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	sess := placeSession(t, s, "Move", 6.5, 4, 8.5)
	pos := world.Pos{X: 8, Y: 4, Z: 8}
	containerPlace(t, s, "beacon", pos)
	s.openContainer(sess, pos)
	c := sess.window.container
	iron := ItemStack{ID: world.ItemIDs["iron_ingot"], Count: 1}
	stone := ItemStack{ID: world.ItemIDs["stone"], Count: 1}
	move := func(slot int, in, left ItemStack, want ...int) {
		t.Helper()
		var changed []int
		got := in
		quickMoveIntoContainer(sess, c, &got, &changed, slot)
		if got != left || !slices.Equal(changed, want) {
			t.Fatalf("from %d carried %v changed %v want %v %v", slot, got, changed, left, want)
		}
	}
	// A full compatible slot cannot change or absorb an item.
	for i := 28; i <= 36; i++ {
		sess.setMenuStack(i, iron.withCount(64))
	}
	move(1, iron.withCount(2), iron.withCount(2))
	sess.setMenuStack(36, iron.withCount(63))
	move(1, iron.withCount(2), iron, 36)
	if sess.menuStack(36) != iron.withCount(64) || !sess.menuStack(0).Empty() {
		t.Fatal("partial transfer paid or lost items")
	}
	move(1, iron, ItemStack{}, 0)
	move(28, iron, ItemStack{}, 1)
	if sess.menuStack(0) != iron || sess.menuStack(1) != iron {
		t.Fatal("occupied payment was replaced")
	}
	// The same path obeys the server's payment tag when overridden.
	sess.setMenuStack(0, ItemStack{})
	local := *c.spec
	local.beaconPayments = map[int32]bool{stone.ID: true}
	c.spec = &local
	move(1, iron, iron)
	move(1, stone, ItemStack{}, 0)
	if sess.menuStack(0) != stone {
		t.Fatal("custom payment failed")
	}
}
