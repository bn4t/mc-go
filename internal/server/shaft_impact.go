package server

import (
	"math"
	"math/rand"
	"slices"
)

func (e *Entity) arrowBaseDamage() float64 {
	if !e.arrowDamageSet {
		return 2
	}
	return e.arrowDamage
}

// Impact rounds the incoming speed to float precision before
// multiplying by the double-precision base damage. Drag acts later.
func (e *Entity) shaftDamage() float32 {
	if e.Type == mustEntityType("trident") {
		return 8
	}
	speed := float32(math.Sqrt(float64(e.MotionX*e.MotionX) + float64(e.MotionY*e.MotionY) + float64(e.MotionZ*e.MotionZ)))
	amount := float64(speed) * e.arrowBaseDamage()
	return float32(math.Ceil(max(0, min(math.MaxInt32, amount))))
}

// Clip once, before any damage changes a velocity or removes an
// entity. An ordinary shaft stops at the nearest face. A piercing
// shaft completes the segment and can still lodge in its end block.
func (s *Server) shaftImpact(e *Entity, kind string, ox, oy, oz float64) bool {
	var hits []projectileContact
	s.scanProjectileBodies(e, ox, oy, oz, true, func(c projectileContact) {
		if !slices.Contains(e.arrowPassed, c.id()) {
			hits = append(hits, c)
		}
	})
	if len(hits) == 0 {
		return false
	}
	slices.SortFunc(hits, compareProjectileContacts)
	piercing := e.arrowPierce > 0
	if !piercing {
		p := hits[0].point
		e.X, e.Y, e.Z = p[0], p[1], p[2]
	}
	for _, hit := range hits {
		if hit.mob != nil {
			name, _ := EntityTypeName(hit.mob.Type)
			if hit.mob.ID != e.LastDeflectedBy && entityTypeInTag(name, "deflects_projectiles") {
				e.reverseShaft(kind, .5)
				e.LastDeflectedBy = hit.mob.ID
				s.playSoundEntity(e.Dim, hit.mob.ID, 199, 5, 1, 1, nil)
				break
			}
		}
		// A level-one shaft survives its second hit. It vanishes
		// when a third distinct body is reached, before damage.
		if piercing && kind != "trident" {
			if len(e.arrowPassed) > int(e.arrowPierce) {
				s.removeShaft(e)
				return true
			}
			e.arrowPassed = append(e.arrowPassed, hit.id())
		}
		accepted := s.strikeShaftTarget(e, kind, hit)
		if kind == "trident" {
			e.tridentDealt = true
			e.reverseShaft(kind, .1)
			break
		}
		if !accepted {
			e.reverseShaft(kind, .1)
		} else if !piercing {
			s.removeShaft(e)
			return true
		}
	}
	if !piercing {
		e.advanceShaft(kind)
	}
	return !piercing
}

func (s *Server) removeShaft(e *Entity) {
	s.entities.Remove(e.ID)
	s.broadcastEntityRemove([]int32{e.ID})
}

func (s *Server) strikeShaftTarget(e *Entity, kind string, hit projectileContact) bool {
	if hit.mob != nil {
		if name, _ := EntityTypeName(hit.mob.Type); entityTypeInTag(name, "redirectable_projectile") {
			s.deflectRedirectable(e, hit.mob)
			return false
		}
	}
	damageType := "arrow"
	if kind == "trident" {
		damageType = "trident"
	}
	shooter := s.sessionByEntityID(e.arrowShooter)
	damage := e.shaftDamage()
	var accepted bool
	if hit.player != nil {
		accepted = s.shaftHitsPlayer(e, hit.player, shooter, damageType, damage)
	} else {
		accepted = s.shaftHitsMob(e, hit.mob, shooter, damageType, damage)
	}
	p := hit.point
	if d := s.dimensionByName(e.Dim); d != nil {
		s.emitGameEvent(d, "projectile_land", p[0], p[1], p[2], nil, "")
	}
	if kind == "trident" {
		if accepted {
			s.channelingStrike(e.arrowShooter, e, p[0], p[1], p[2])
		}
		s.playSoundSrc(e.Dim, e.X, e.Y, e.Z, 1625, 6, 1, 1, nil)
	} else if accepted {
		s.playSoundSrc(e.Dim, e.X, e.Y, e.Z, 85, 6, 1, 1.2/(float32(rand.Float32()*.2)+.9), nil)
	}
	return accepted
}

// Without a resolved owner the shaft occupies both slots in the
// damage event. The victim still receives the incoming impulse.
func (e *Entity) shaftCause() int32 {
	if e.arrowShooter != 0 {
		return e.arrowShooter
	}
	return e.ID
}

func (s *Server) shaftHitsMob(e, t *Entity, shooter *Session, kind string, damage float32) bool {
	ominous := t.Equips[equipHelmet].Ominous
	h := s.applyMobHit(t, damage, kind, shooter, &damageInfo{typeName: kind, cause: e.shaftCause(), direct: e.ID})
	if !h.accepted {
		return false
	}
	if kind == "arrow" && e.arrowPierce <= 0 && t.Living {
		t.embedded.count++
		t.MetaDirty = true
	}
	if e.Type == mustEntityType("spectral_arrow") {
		s.mobGiveEffect(t, effectGlowing, 0, e.spectralDuration(), false)
	}
	for _, eff := range e.arrowEffects {
		mobAddEffect(t, eff.id, 0, s.gameTime()+int64(eff.dur), s.gameTime())
	}
	if e.FireTicks > 0 {
		s.igniteMob(t, 100)
	}
	if shooter != nil {
		s.firePlayerHurtEntity(shooter, kind, true, damage, "", false)
		if h.died {
			if tn, ok := EntityTypeName(t.Type); ok {
				ax, _, az, _, _, _ := shooter.Pos()
				s.firePlayerKilledEntityDamage(shooter, tn, t.X, t.Z, ax, az, true, kind, ominous)
				s.fireKillNearSculk(shooter, t.X, t.Y, t.Z, t.Dim)
				if e.arrowWeapon != "" {
					s.fireKilledByArrow(shooter, tn, e.arrowWeapon)
				}
			}
		}
	}
	return true
}

func (s *Server) shaftHitsPlayer(e *Entity, victim, shooter *Session, kind string, damage float32) bool {
	msg := translatable("death.attack."+kind, literal(victim.getName()))
	if shooter != nil {
		msg = translatable("death.attack."+kind, literal(victim.getName()), literal(shooter.getName()))
	}
	_, accepted := s.applyPlayerHit(victim, damage, msg, damageSource{
		typeName: kind, cause: e.shaftCause(), direct: e.ID,
	})
	if !accepted {
		return false
	}
	if kind == "arrow" && e.arrowPierce <= 0 {
		victim.embedded.count++
	}
	if e.Type == mustEntityType("spectral_arrow") {
		s.playerGiveEffect(victim, effectGlowing, 0, e.spectralDuration(), false)
	}
	for _, eff := range e.arrowEffects {
		s.playerGiveEffect(victim, eff.id, 0, eff.dur, false)
	}
	if e.FireTicks > 0 && victim.fireTicks < 100 {
		victim.fireTicks = 100
	}
	if shooter != nil {
		s.firePlayerHurtEntity(shooter, kind, true, damage, "", false)
		if kind == "arrow" && !e.Silent && shooter.ver.Protocol == ProtocolVersion {
			_ = s.sendGameEvent(shooter, 6, 0)
		}
	}
	return true
}
