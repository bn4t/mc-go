package server

import (
	"strings"

	"mc-go/internal/world"
)

// useCandleCake handles the candle hit before the main-hand cake bite.
// Igniters still use their existing item-on-block path.
func (s *Server) useCandleCake(sess *Session, d *dimension, pos world.Pos, state world.Block, hand int32, hitY float64) bool {
	name := bstate(state)
	candleName, ok := strings.CutSuffix(name, "_cake")
	if !ok || !blockTagHas("candle_cakes", name) {
		return false
	}
	mode := sess.mode()
	if mode == GameModeSpectator || sess.dead {
		return false
	}
	held, _ := sess.stackForHand(hand)
	item := world.ItemNames[held.ID]
	if !held.Empty() && (item == "flint_and_steel" || item == "fire_charge") {
		return false
	}
	if held.Empty() && hitY > 0.5 && propIs(state, "lit", "true") {
		return s.extinguishCandleAt(sess, d, pos, state)
	}
	if hand != 0 || (sess.food >= defaultFood && mode != GameModeCreative) {
		return false
	}
	next, ok := world.BlockStateOf("cake", map[string]string{"bites": "1"})
	if !ok {
		return false
	}

	sess.addCustomStat("eat_cake_slice", 1)
	sess.addFood(2, 0.4)
	s.emitGameEvent(d, "eat", float64(pos.X)+.5, float64(pos.Y)+.5, float64(pos.Z)+.5, sess, "")
	s.setNaturalBlock(d, pos, next)
	// Pair the dropped item while the world update is still queued and
	// before the action sends the owner's prediction corrections.
	if s.gameRuleBool("minecraft:block_drops") {
		if id, ok := world.ItemID(candleName); ok {
			s.spawnItemDrop(d.name, pos, ItemStack{ID: id, Count: 1})
		}
	}
	return true
}
