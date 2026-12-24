package server

import (
	"math"

	"mc-go/internal/world"
)

// A refusal resets the same display counter even when the world is
// frozen. Unlike the offer preview voice there is no sound cooldown.
func (s *Server) refuseTrade(e *Entity) {
	if e.unhappyTicks != 40 {
		e.unhappyTicks = 40
		e.MetaDirty = true
	}
	s.mobPositionedSound(e, soundEventIDs["entity.villager.no"], srcNeutral, 1, voicePitchE(e))
}

// Payment feedback is tied to the merchant's ambient voice clock. The
// first twenty ticks after a voice or a purchase are quiet. A selection
// can update the inputs one at a time, so the first nonempty payment
// can be audible even if the finished pair will give another result.
func (s *Server) merchantFeedback(e *Entity) {
	m := e.trading
	if m == nil || m.slots[merchantBuyA].Empty() && m.slots[merchantBuyB].Empty() {
		return
	}
	kind, _ := EntityTypeName(e.Type)
	interval := mobAmbient[kind].interval
	if e.ambientSoundTime <= 20-interval {
		return
	}
	e.ambientSoundTime = -interval
	response := ".no"
	if offer, _ := m.matchingOffer(e); offer != nil {
		response = ".yes"
	}
	s.mobPositionedSound(e, soundEventIDs["entity."+kind+response], srcNeutral, 1, voicePitchE(e))
}

// The temporary discount uses the base price of the first ingredient.
// Each offer gets at least one unit off before the final cost is clamped.
// The discount stays in place if the effect expires during the trade.
func (e *Entity) applyHeroDiscount(sess *Session) {
	hero, ok := sessEffect(sess, effectHeroOfVillage, sess.effectNow())
	if !ok {
		return
	}
	fraction := 0.3 + 0.0625*float64(hero.amplifier)
	for i := range e.Offers {
		o := &e.Offers[i]
		discount := int32(math.Floor(fraction * float64(o.buy.Count)))
		o.specialPriceDiff -= max(1, discount)
	}
}

func (s *Server) canStartTrade(sess *Session, e *Entity, hand int32) bool {
	name, ok := EntityTypeName(e.Type)
	if !ok || (name != "villager" && name != "wandering_trader") {
		return false
	}
	if held, _ := sess.stackForHand(hand); held.ID == world.ItemIDs["villager_spawn_egg"] {
		return false
	}
	villager := name == "villager"
	if e.Baby {
		if villager {
			s.refuseTrade(e)
		}
		return false
	}
	if len(e.Offers) == 0 {
		// Unemployed villagers and nitwits have no recipe pool. Even an
		// offhand request initializes their empty Offers compound.
		if e.Offers == nil && villager && (e.VillagerProfID == 0 || e.Profession == "nitwit") {
			e.Offers = []merchantOffer{}
		}
		if hand == 0 {
			if villager {
				s.refuseTrade(e)
			}
			sess.addCustomStat("talked_to_villager", 1)
		}
		return false
	}
	// Keep unrepresentable trades intact without weakening an ingredient
	// or assigning a different meaning to another recipe's index.
	for _, o := range e.Offers {
		if o.unmodeled != nil {
			return false
		}
	}
	if hand == 0 {
		sess.addCustomStat("talked_to_villager", 1)
	}
	if villager {
		e.applyReputationPrice(sess.uuid)
		e.applyHeroDiscount(sess)
	}
	return true
}
