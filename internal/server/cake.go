package server

import (
	"strconv"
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
	if hand != 0 || !s.eatCakeSlice(sess, d, pos, 0) {
		return false
	}
	// Pair the dropped item while the world update is still queued and
	// before the action sends the owner's prediction corrections.
	if s.gameRuleBool("minecraft:block_drops") {
		if id, ok := world.ItemID(candleName); ok {
			s.spawnItemDrop(d.name, pos, ItemStack{ID: id, Count: 1})
		}
	}
	return true
}

// usePlainCake gives the clicked hand's candle priority over the
// default main-hand bite on a fresh cake.
func (s *Server) usePlainCake(sess *Session, d *dimension, pos world.Pos, state world.Block, hand int32) bool {
	bites := propInt(state, "bites")
	if bites == 0 && s.attachCandleToCake(sess, d, pos, hand) {
		return true
	}
	return hand == 0 && s.eatCakeSlice(sess, d, pos, bites)
}

func (s *Server) attachCandleToCake(sess *Session, d *dimension, pos world.Pos, hand int32) bool {
	mode := sess.mode()
	if mode == GameModeSpectator || sess.dead {
		return false
	}
	held, slot := sess.stackForHand(hand)
	name := world.ItemNames[held.ID]
	if held.Empty() || !itemTagHas("candles", name) {
		return false
	}

	cake, ok := world.BlockStateOf(name+"_cake", map[string]string{"lit": "false"})
	if !ok {
		return false
	}
	if mode != GameModeCreative {
		sess.consumeSlot(slot, 1)
	}
	s.blockSoundAt(d, pos, "block.cake.add_candle", 1, 1)
	s.setNaturalBlock(d, pos, cake)
	s.emitGameEvent(d, "block_change", float64(pos.X)+.5, float64(pos.Y)+.5, float64(pos.Z)+.5, sess, "")
	sess.addItemStat(statUsed, held.ID, 1)
	return true
}

func (s *Server) eatCakeSlice(sess *Session, d *dimension, pos world.Pos, bites int) bool {
	mode := sess.mode()
	if sess.dead || mode == GameModeSpectator || (sess.food >= defaultFood && mode != GameModeCreative) {
		return false
	}
	next := world.Air
	if bites < 6 {
		var ok bool
		next, ok = world.BlockStateOf("cake", map[string]string{"bites": strconv.Itoa(bites + 1)})
		if !ok {
			return false
		}
	}

	sess.addCustomStat("eat_cake_slice", 1)
	sess.addFood(2, 0.4)
	x, y, z := float64(pos.X)+.5, float64(pos.Y)+.5, float64(pos.Z)+.5
	s.emitGameEvent(d, "eat", x, y, z, sess, "")
	s.setNaturalBlock(d, pos, next)
	if next == world.Air {
		s.emitGameEvent(d, "block_destroy", x, y, z, sess, "")
	}
	return true
}
