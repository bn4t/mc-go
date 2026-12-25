package server

import (
	"mc-go/internal/data"
	"mc-go/internal/world"
)

// Pickup uses open box intersections. The mob's reach grows by one
// block horizontally and the ground item's own quarter-block size
// counts on all axes, including contact just below the mob's feet.
func (s *Server) mobItemPickup(m *Entity, items []*Entity) {
	if len(items) == 0 || m.Dying || m.Health <= 0 || !s.mobCanPickUpLoot(m) {
		return
	}
	dims := entityBBDims(m)
	half := dims[0]*.5 + 1
	reach := aabb{m.X - half, m.Y, m.Z - half, m.X + half, m.Y + dims[1], m.Z + half}
	for _, it := range items {
		if it.Item.Empty() || it.Dim != m.Dim || it.PickupDelay > 0 || it.Dormant {
			continue
		}
		box := aabb{it.X - .125, it.Y, it.Z - .125, it.X + .125, it.Y + .25, it.Z + .125}
		if !reach.intersects(box) || !s.mobWantsItem(m, it.Item) {
			continue
		}
		s.mobPickUpItem(m, it)
		if !s.mobCanPickUpLoot(m) {
			return
		}
	}
}

// mobCanPickUpLoot mirrors the per-type canPickUpLoot overrides: a
// sulfur cube picks up while its body slot is empty; other mobs need
// the CanPickUpLoot flag (set by /summon NBT or spawn rules).
func (s *Server) mobCanPickUpLoot(e *Entity) bool {
	name, ok := EntityTypeName(e.Type)
	if !ok {
		return false
	}
	if name == "sulfur_cube" {
		return e.BodyItem.Empty()
	}
	return e.CanPickUpLoot
}

// mobWantsItem is the wantsToPickUp predicate: piglins take
// #piglin_loved stacks (adult behavior — babies and the repellent/
// holding subtleties of PiglinAi are not modeled), sulfur cubes
// swallow one #sulfur_cube_swallowable item, everything else takes
// nothing for now (generic equipToSlot pickup is unmodeled).
func (s *Server) mobWantsItem(m *Entity, it ItemStack) bool {
	name, ok := EntityTypeName(m.Type)
	if !ok {
		return false
	}
	iname, ok := world.ItemName(it.ID)
	if !ok {
		return false
	}
	switch name {
	case "piglin":
		return itemTagHas("piglin_loved", iname)
	case "sulfur_cube":
		return !m.Baby && m.sulfur.pickup <= 0 && itemTagHas("sulfur_cube_swallowable", iname)
	}
	return false
}

// itemTagHas reports whether the item tag contains the member.
func itemTagHas(tag, name string) bool {
	for _, m := range data.ItemTags[tag] {
		if m == name {
			return true
		}
	}
	return false
}

// mobPickUpItem is Mob.pickUpItem plus LivingEntity.onItemPickup:
// the mob claims the stack, the item entity shrinks/discards, and a
// player-thrown item fires thrown_item_picked_up_by_entity for the
// thrower. Sulfur cubes take a single item into BODY (vanilla's
// split(1)); a piglin takes the whole stack into its inventory.
func (s *Server) mobPickUpItem(m *Entity, it *Entity) {
	name, _ := EntityTypeName(m.Type)
	if sess := s.sessionByEntityID(s.itemThrowerID(it)); sess != nil {
		s.fireThrownItemPickedUp(sess, it.Item, name)
	}
	take := it.Item.Count
	if name == "sulfur_cube" {
		take = 1
		m.BodyItem = it.Item.withCount(1)
		m.setGuaranteedDrop("body")
		m.markEquipDelta(6)
		s.mobPositionedSound(m, soundEventIDs["entity.sulfur_cube.absorb"], 6, 1, 1)
		s.broadcastTakeItem(m.Dim, it.ID, m.ID, take)
	}
	it.Item.Count -= take
	if it.Item.Count <= 0 {
		it.Item = ItemStack{}
		s.entities.Remove(it.ID)
		s.broadcastEntityRemoveIn(it.Dim, nil, []int32{it.ID})
		return
	}
	s.broadcastEntityMetadata(it.ID, encodeItemMetadata(it.Item))
}
