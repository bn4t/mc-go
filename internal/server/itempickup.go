package server

import (
	"math/rand"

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

// Piglins collect nuggets in bulk and admire loved items one at a time.
// Sulfur cubes can swallow a tagged block once their timers allow it.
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
		if iname == "gold_nugget" {
			return m.canStorePiglinStack(it)
		}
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
	if name == "piglin" && mustItemName(it.Item.ID) == "gold_nugget" {
		s.pickUpPiglinNuggets(m, it)
		return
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
		m.setMobEquipment(equipOffHand, taken)
		m.setGuaranteedDrop("offhand")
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
	// Taking one admired item shrinks the original stack in place.
	// The take packet already accounts for it on the client.
	if name != "piglin" {
		s.broadcastEntityMetadata(it.ID, encodeItemMetadata(it.Item))
	}
}

// The pickup covers the entire original drop, even when just one
// nugget fits. The client sees that entity leave before any remainder.
func (s *Server) pickUpPiglinNuggets(m, it *Entity) {
	taken := it.Item
	s.broadcastTakeItem(m.Dim, it.ID, m.ID, taken.Count)
	it.Item = ItemStack{}
	s.entities.Remove(it.ID)
	s.broadcastEntityRemoveIn(it.Dim, nil, []int32{it.ID})
	if m.Equips[equipMainHand].Empty() {
		m.setMobEquipment(equipMainHand, taken)
		m.setGuaranteedDrop("mainhand")
		m.PersistenceRequired = true
		return
	}
	s.throwPiglinRemainder(m, m.storePiglinStack(taken))
}

// Successful storage still creates a short-lived drop. An empty
// remainder pairs without a slot and disappears on its first tick.
func (s *Server) throwPiglinRemainder(m *Entity, stack ItemStack) {
	eye := commandTypeEyes["piglin"]
	if m.Baby {
		eye = commandBabyEyes["piglin"]
	}
	const lift = float64(float32(.3))
	y := m.Y + float64(eye*float32(entityAttachmentScale(m))) - lift
	e := s.entities.Spawn(&Entity{
		Type: mustEntityType("item"), Dim: m.Dim, X: m.X, Y: y, Z: m.Z,
		MotionY: lift, Yaw: rand.Float32() * 360, Item: stack, PickupDelay: 10,
		Thrower: m.ID, ThrowerUUID: m.UUID, HasThrowerUUID: true,
	})
	s.broadcastEntitySpawn(nil, *e)
	if !stack.Empty() {
		e.dataSync = encodeItemMetadata(stack)
		e.dataSyncTick = s.gameTime()
	}
}
