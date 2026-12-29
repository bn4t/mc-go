package server

import (
	"math"
	"math/rand"
)

// AnimalMakeLove uses a shared breed target. Only the goat that
// started the approach owns the deadline. These memories and the
// nearest-living sensor phase are transient.
type goatCourtship struct {
	partner int32
	due     int64
	senseAt int64
}

func goatCanBreed(e *Entity) bool {
	return e.Living && !e.Dying && e.Health > 0 && e.Age == 0 && !e.Baby && e.InLove > 0 && !e.PanicActive
}

func (s *Server) goatSeesMate(e, m *Entity, d2 float64) bool {
	reach := s.mobAttr(e, "goat", "follow_range", 16)
	return d2 <= reach*reach && s.hostileLOS(e.Dim, e.X, hostileEye(e), e.Z, m.X, hostileEye(m), m.Z)
}

func (s *Server) goatFindMate(e *Entity) *Entity {
	var match *Entity
	best := math.Inf(1)
	for _, m := range s.entities.Live() {
		if m == e || m.Type != e.Type || m.Dim != e.Dim || m.courtship.partner != 0 || !goatCanBreed(m) {
			continue
		}
		dx, dy, dz := m.X-e.X, m.Y-e.Y, m.Z-e.Z
		d2 := float64(dx*dx) + float64(dy*dy) + float64(dz*dz)
		if d2 < best && s.goatSeesMate(e, m, d2) {
			best, match = d2, m
		}
	}
	return match
}

func endGoatCourtship(e, m *Entity) {
	e.courtship.partner, e.courtship.due = 0, 0
	if m != nil && m.courtship.partner == e.ID {
		m.courtship.partner, m.courtship.due = 0, 0
	}
}

// GoatAi uses AnimalMakeLove in place of the sixty-tick BreedGoal.
// A NoAI goat may be the target of an active goat. A pair with no
// running brain cannot start a courtship.
func (s *Server) goatBreedStep(e *Entity) bool {
	c := &e.courtship
	now := s.clock.count
	// Sensor.randomlyDelayStart chooses 0..19. The first brain tick
	// decrements that counter before testing it, including for adults
	// that have yet to be fed.
	if c.senseAt == 0 {
		c.senseAt = now + int64(max(0, rand.Intn(20)-1))
	}
	var mate *Entity
	if c.partner != 0 {
		mate, _ = s.entities.GetPtr(c.partner)
		if mate == nil || mate.courtship.partner != e.ID || mate.Dim != e.Dim ||
			!goatCanBreed(e) || !goatCanBreed(mate) ||
			(c.due == 0 && (mate.NoAI || mate.courtship.due < now)) {
			endGoatCourtship(e, mate)
			return false
		}
	} else {
		if !goatCanBreed(e) {
			return false
		}
		if now < c.senseAt {
			return false
		}
		c.senseAt = now + 20
		mate = s.goatFindMate(e)
		if mate == nil {
			return false
		}
		c.partner, c.due = mate.ID, now+60+int64(rand.Intn(50))
		mate.courtship.partner = e.ID
	}
	dx, dy, dz := mate.X-e.X, mate.Y-e.Y, mate.Z-e.Z
	d2 := float64(dx*dx) + float64(dy*dy) + float64(dz*dz)
	if c.due != 0 && now >= c.senseAt {
		c.senseAt = now + 20
		if !s.goatSeesMate(e, mate, d2) {
			endGoatCourtship(e, mate)
			return false
		}
	}
	mobTurnToward(e, dx, dz, 90)
	e.LookYaw = e.Yaw
	if c.due != 0 && now >= c.due {
		ready := now == c.due && d2 < 9
		endGoatCourtship(e, mate)
		if ready {
			s.breedPair(e, mate, "goat")
			// The initiating parent's age pass follows its brain in vanilla.
			// Here its age pass already ran. The mate ticks in its own turn.
			e.Age--
		}
		return true
	}
	// GoatAi's walk target closes to two blocks.
	blocks := func(a, b float64) float64 { return math.Abs(math.Floor(a) - math.Floor(b)) }
	if blocks(e.X, mate.X)+blocks(e.Y, mate.Y)+blocks(e.Z, mate.Z) > 2 {
		s.mobTravelStep(e, s.dimWorld(e.Dim), s.mobAttr(e, "goat", "movement_speed", 0.2))
	}
	return true
}

// The selected parent passes on a scream unconditionally. Otherwise
// the kid has the 2% spontaneous chance. Missing horns never transfer.
func goatKidTraits(a, b goatTraits, first bool, roll float64) goatTraits {
	if !first {
		a = b
	}
	return goatTraits{Screaming: a.Screaming || roll < 0.02}
}
