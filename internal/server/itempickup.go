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
		if it.Type != mustEntityType("item") || it.Item.Empty() || it.Dim != m.Dim || it.PickupDelay > 0 || it.Dormant {
			continue
		}
		box := aabb{it.X - .125, it.Y, it.Z - .125, it.X + .125, it.Y + .25, it.Z + .125}
		if !reach.intersects(box) || !s.mobWantsItem(m, it.Item) {
			continue
		}
		// A previous actor may have removed this item after the
		// candidate list was taken, for example through a merge.
		if live, ok := s.entities.GetPtr(it.ID); !ok || live != it {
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

// Piglins admire loved items one at a time. Sulfur cubes can
// swallow a tagged block once the growth and pickup timers allow it.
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
		held := m.Equips[equipOffHand]
		previous, _ := world.ItemName(held.ID)
		return itemTagHas("piglin_loved", iname) && (held.Empty() || !itemTagHas("piglin_loved", previous))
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

// Credit the original throw before the remaining ground stack changes.
// Equipment publication belongs to the mob's next frame.
func (s *Server) mobPickUpItem(m, it *Entity) {
	name, _ := EntityTypeName(m.Type)
	if sess := s.sessionByEntityID(s.itemThrowerID(it)); sess != nil {
		s.fireThrownItemPickedUp(sess, it.Item, name)
	}
	taken := it.Item.withCount(1)
	s.broadcastTakeItem(m.Dim, it.ID, m.ID, taken.Count)
	switch name {
	case "sulfur_cube":
		m.BodyItem = taken
		m.setGuaranteedDrop("body")
		m.markEquipDelta(6)
		s.mobPositionedSound(m, soundEventIDs["entity.sulfur_cube.absorb"], 6, 1, 1)
	case "piglin":
		if old := m.Equips[equipOffHand]; !old.Empty() {
			if d := s.spawnItemDropAt(m.Dim, m.X, m.Y, m.Z, old); d != nil {
				d.PickupDelay = 10
			}
		}
		if m.Equips == nil {
			m.Equips = map[int32]ItemStack{}
		}
		m.Equips[equipOffHand] = taken
		m.setGuaranteedDrop("offhand")
		m.markEquipDelta(equipOffHand)
	}
	it.Item.Count -= taken.Count
	if it.Item.Count == 0 {
		it.Item = ItemStack{}
		// A cube leaves an empty stack for the item's turn. If that
		// turn has already passed it disappears on the next world tick.
		if name == "sulfur_cube" && m.ID > it.ID {
			return
		}
		s.entities.Remove(it.ID)
		s.broadcastEntityRemoveIn(it.Dim, nil, []int32{it.ID})
		return
	}
	s.broadcastEntityMetadata(it.ID, encodeItemMetadata(it.Item))
}
