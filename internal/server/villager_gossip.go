package server

import (
	"bytes"
	"maps"
	"math"
	"slices"

	"mc-go/internal/nbt"
)

// Each target can have several independent reputation values. The
// special price depends on their weighted sum at the time of opening.
type gossipKind uint8

const (
	majorNegative gossipKind = iota
	minorNegative
	minorPositive
	majorPositive
	tradingGossip
)

var gossipTypes = [...]struct {
	name                 string
	weight, limit, decay int32
}{
	majorNegative: {"major_negative", -5, 100, 10},
	minorNegative: {"minor_negative", -1, 200, 20},
	minorPositive: {"minor_positive", 1, 25, 1},
	majorPositive: {"major_positive", 5, 20, 0},
	tradingGossip: {"trading", 1, 25, 2},
}

type gossipValues [len(gossipTypes)]int32
type villagerGossips map[[16]byte]gossipValues

func readVillagerGossips(field any) villagerGossips {
	list, _ := field.(nbt.List)
	var g villagerGossips
	for _, raw := range list.Items {
		entry, _ := raw.(map[string]any)
		words, _ := entry["Target"].([]int32)
		value := nbtNumberOr(entry["Value"], 0)
		if len(words) != 4 || value <= 0 {
			continue
		}
		target := uuidFromInts(words)
		name, _ := entry["Type"].(string)
		for i, kind := range gossipTypes {
			if name != kind.name {
				continue
			}
			if g == nil {
				g = make(villagerGossips)
			}
			// A native save can contain positive values outside the range
			// produced by a new event. The last duplicate wins.
			values := g[target]
			values[i] = value
			g[target] = values
			break
		}
	}
	return g
}

func (g villagerGossips) saved() nbt.List {
	var list nbt.List
	// Native map iteration has no stable order. Use a stable ordering
	// for repeated saves and /data comparisons.
	targets := slices.SortedFunc(maps.Keys(g), func(a, b [16]byte) int { return bytes.Compare(a[:], b[:]) })
	for _, target := range targets {
		for i, n := range g[target] {
			if n <= 0 {
				continue
			}
			list.Elem = nbt.TagCompound
			list.Items = append(list.Items, map[string]any{"Target": uuidIntArray(target), "Type": gossipTypes[i].name, "Value": n})
		}
	}
	return list
}

func (e *Entity) applyReputationPrice(buyer [16]byte) {
	var score int32
	for i, n := range e.gossips[buyer] {
		score += n * gossipTypes[i].weight
	}
	if score == 0 {
		return
	}
	for i := range e.Offers {
		o := &e.Offers[i]
		o.specialPriceDiff -= nbtFloatInt(math.Floor(float64(float32(score) * o.priceMul)))
	}
}

func (e *Entity) addGossip(target [16]byte, kind gossipKind, n int32) {
	if e.gossips == nil {
		e.gossips = make(villagerGossips)
	}
	values := e.gossips[target]
	values[kind] = min(gossipTypes[kind].limit, values[kind]+n)
	e.gossips[target] = values
}

// LastGossipDecay is an absolute world age. An overdue villager
// applies just one day's change, even after a long absence.
func (e *Entity) decayGossip(now int64) {
	if e.lastGossipDecay == 0 {
		e.lastGossipDecay = now
		return
	}
	if now < e.lastGossipDecay+24000 {
		return
	}
	e.lastGossipDecay = now
	for target, v := range e.gossips {
		for i, n := range v {
			n -= gossipTypes[i].decay
			if n < 2 {
				n = 0
			}
			v[i] = n
		}
		if v == (gossipValues{}) {
			delete(e.gossips, target)
		} else {
			e.gossips[target] = v
		}
	}
}

func (s *Server) villagerTradeTick(e *Entity) {
	if !e.NoAI {
		// Count before releasing an unemployed seller's buyer. A trade
		// that is still active at the start of this tick pauses promotion.
		if e.trading == nil && e.promotionTicks > 0 {
			e.promotionTicks--
			if e.promotionTicks == 0 {
				e.VillagerLevel++
				if extra, ok := s.generateMerchantOffers(e, "villager"); ok {
					e.Offers = append(e.Offers, extra...)
				}
				regen, _ := MobEffectID("regeneration")
				s.mobGiveEffect(e, regen, 0, 200, false)
				e.MetaDirty = true
			}
		}
		// A whole batch, including a shift purchase, leaves only the most
		// recent buyer to credit on the next AI tick.
		if buyer := e.pendingTrade; buyer != nil {
			e.pendingTrade = nil
			e.addGossip(*buyer, tradingGossip, 2)
			s.broadcastEntityEventTo(nil, e.Dim, e.ID, 14)
		}
		if e.trading != nil && e.VillagerProfID == 0 {
			e.stopTrading(e.trading)
		}
	}
	e.decayGossip(s.gameTime())
}
