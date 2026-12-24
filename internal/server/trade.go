package server

// Merchant menus share the player inventory and three local slots. The
// initial content snapshot precedes the offer list. The two cost stacks
// use exact component predicates, while the result is an ordinary slot.

import (
	"strings"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/world"
)

// merchantOffer is one recipe from a merchant's Offers.Recipes NBT.
// buyB is the optional second cost (empty when absent).
type merchantOffer struct {
	buy, buyB, sell  ItemStack
	uses, maxUses    int32
	xp               int32
	rewardExp        bool
	specialPriceDiff int32
	priceMul         float32
	demand           int32
	unmodeled        map[string]any // native record retained until all stack fields are supported
}

// merchantState is the per-window merchant menu state.
type merchantState struct {
	entID   int32
	sel     int32 // selected offer index, -1 until select_trade
	slots   [3]ItemStack
	offhand ItemStack // the merchant menu does not expose this inventory cell
}

const (
	menuMerchant    = 19
	merchantBuyA    = 0
	merchantBuyB    = 1
	merchantResult  = 2
	merchantOffNone = -1
)

// snbtItemCost reads an ItemCost/ItemStack compound {id, count}.
func snbtItemCost(v *snbtTag) ItemStack {
	var it ItemStack
	it.Count = 1
	if iv, ok := v.vals["id"]; ok && iv.str != "" {
		if id, ok := world.ItemID(strings.TrimPrefix(iv.str, "minecraft:")); ok {
			it.ID = id
		}
	}
	if cv, ok := v.vals["count"]; ok {
		if n := snbtNum(cv); n > 0 {
			it.Count = int32(n)
		}
	}
	return it
}

// Both hands can start a trade. The offer owner remains the entity.
func (s *Server) tradeVillager(sess *Session, eid, hand int32) {
	e, ok := s.entities.GetPtr(eid)
	if !ok || e.Dying || e.Dim != sess.dimName() || e.Baby || e.trading != nil || len(e.Offers) == 0 {
		return
	}
	name, ok := EntityTypeName(e.Type)
	if !ok || (name != "villager" && name != "wandering_trader") {
		return
	}
	// Do not hand out a cheaper trade or change the indices of its
	// neighbors by dropping an unrepresentable recipe.
	for _, o := range e.Offers {
		if o.unmodeled != nil {
			return
		}
	}
	if hand == 0 {
		sess.addCustomStat("talked_to_villager", 1)
	}
	id := sess.beginContainer(true)
	m := &merchantState{entID: eid, sel: merchantOffNone, offhand: sess.stackAt(slotOffhand)}
	e.trading = m
	w := &openWindow{id: id, dim: sess.dimension(), merchant: m, kind: menuMerchant}
	sess.windowMu.Lock()
	sess.initializeWindowLocked(w, 0)
	sess.windowMu.Unlock()

	var b protocol.Buffer
	b.VarInt(id)
	b.VarInt(menuMerchant)
	b.Raw(entityDisplayName(e).content())
	_ = sess.write(sess.ids().PlayOpenScreen, b.Bytes())
	s.sendMerchantContent(sess, w)
	s.sendMerchantOffers(sess, w, e)
}

// sendMerchantOffers emits the merchant_offers packet for an open
// merchant window: offers with the entity's current use counts.
func (s *Server) sendMerchantOffers(sess *Session, w *openWindow, e *Entity) {
	var b protocol.Buffer
	b.VarInt(w.id)
	b.VarInt(int32(len(e.Offers)))
	for _, o := range e.Offers {
		if !sess.writeMerchantCost(&b, o.buy) {
			return
		}
		sess.writeSlot(&b, o.sell)
		if o.buyB.Empty() {
			b.Bool(false)
		} else {
			b.Bool(true)
			if !sess.writeMerchantCost(&b, o.buyB) {
				return
			}
		}
		b.Bool(o.uses >= o.maxUses) // outOfStock
		b.Int(o.uses)
		b.Int(o.maxUses)
		b.Int(o.xp)
		b.Int(o.specialPriceDiff)
		b.Float(o.priceMul)
		b.Int(o.demand)
	}
	name, _ := EntityTypeName(e.Type)
	progress := name == "villager"
	if progress {
		b.VarInt(e.VillagerLevel)
		b.VarInt(e.VillagerXP)
	} else {
		b.VarInt(1)
		b.VarInt(0)
	}
	b.Bool(progress)
	b.Bool(progress)
	_ = sess.write(sess.ids().PlayMerchantOffers, b.Bytes())
}

// Project the cost through the same item and component registries as
// slots. An exact predicate has additions only. The item holder comes
// before the count and there is no removed-component count.
func (sess *Session) writeMerchantCost(b *protocol.Buffer, it ItemStack) bool {
	p, err := sess.javaProfile()
	var slot protocol.Buffer
	// Costs carry a positive VarInt, independent of the slot count limit.
	projected := it
	projected.Count = 1
	if err != nil || it.Empty() || p.writeSlot(&slot, projected) != nil {
		sess.closeQueue()
		return false
	}
	r := protocol.NewPacketReader(slot.Bytes())
	_, _ = r.VarInt() // synthetic slot count
	id, _ := r.VarInt()
	added, _ := r.VarInt()
	removed, err := r.VarInt()
	if err != nil || removed != 0 {
		sess.closeQueue()
		return false
	}
	b.VarInt(id)
	b.VarInt(it.Count)
	b.VarInt(added)
	if added < 2 {
		b.Raw(slot.Bytes()[slot.Len()-r.Remaining():])
		return true
	}
	// Predicate entries follow the component compound's key order.
	// Reuse the dialect's payload reader to split the already projected
	// bytes, including any nested stacks, without sorting ordinary slots.
	dialect, err := slotDialectFor(p)
	if err != nil {
		sess.closeQueue()
		return false
	}
	domain := dialect.builtin[slotComponentDomain]
	projector := slotProjector{source: dialect, target: dialect}
	entries := make(map[string]any, added)
	var scratch protocol.Buffer
	for range added {
		start := slot.Len() - r.Remaining()
		typ, err := r.VarInt()
		if err != nil || typ < 0 || int(typ) >= len(domain.names) || projector.component(r, &scratch, domain.to776[typ], 0) != nil {
			sess.closeQueue()
			return false
		}
		entries[domain.names[typ]] = slot.Bytes()[start : slot.Len()-r.Remaining()]
	}
	for _, key := range nbt.OrderedKeys(entries) {
		b.Raw(entries[key].([]byte))
	}
	return true
}

// sendMerchantContent syncs the merchant window: 3 menu slots + the
// 36 player slots + carried, like sendContainerMenuContent.
func (s *Server) sendMerchantContent(sess *Session, w *openWindow) {
	sess.windowMu.Lock()
	state := sess.windowState
	sess.windowMu.Unlock()
	var b protocol.Buffer
	b.VarInt(w.id)
	b.VarInt(state)
	b.VarInt(int32(w.menuSize()))
	for i := 0; i < w.menuSize(); i++ {
		sess.writeSlot(&b, sess.menuStack(i))
	}
	sess.writeSlot(&b, sess.carried)
	_ = sess.write(sess.ids().PlayContainerContent, b.Bytes())
}

// A merchant belongs to one window at a time, including across players.
// Teleport and removal can end a trade before the old menu is cleaned up.
// That late cleanup must not release the next buyer or change their price.
func (e *Entity) stopTrading(m *merchantState) {
	if m == nil || e.trading != m {
		return
	}
	e.trading = nil
	if kind, _ := EntityTypeName(e.Type); kind == "villager" {
		for i := range e.Offers {
			e.Offers[i].specialPriceDiff = 0
		}
	}
}

func (s *Server) merchantForMenu(sess *Session, w *openWindow) *Entity {
	m := w.merchant
	e, ok := s.entities.GetPtr(m.entID)
	if !ok || e.trading != m || e.Dying || e.Dim != sess.dimName() || w.dim != sess.dimension() {
		return nil
	}
	size := entityBBDims(e)
	if !withinPlayerEntityRange(sess, e.X, e.Y, e.Z, size[0], size[1], 4) {
		return nil
	}
	return e
}

// merchantClose returns the payment slots' contents to the player
// (vanilla MerchantMenu.removed places them back in the inventory).
func (s *Server) merchantClose(sess *Session, w *openWindow, dropped bool) {
	m := w.merchant
	if !dropped && !menuRemoteStackEqual(m.offhand, sess.stackAt(slotOffhand)) {
		sess.pendingInventoryChanges.Or(1 << slotOffhand)
	}
	if e, ok := s.entities.GetPtr(m.entID); ok {
		e.stopTrading(m)
	}
	for i := merchantBuyA; i <= merchantBuyB; i++ {
		it := m.slots[i]
		if it.Empty() {
			continue
		}
		m.slots[i] = ItemStack{}
		if dropped {
			s.dropMenuItem(sess, it)
		} else {
			sess.pendingInventoryChanges.Or(s.placeBackInInventory(sess, it))
		}
	}
}
