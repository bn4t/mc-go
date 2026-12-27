package server

import (
	"math"
	"math/rand"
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
	speed := float32(math.Sqrt(e.MotionX*e.MotionX + e.MotionY*e.MotionY + e.MotionZ*e.MotionZ))
	amount := float64(speed) * e.arrowBaseDamage()
	return float32(math.Ceil(max(0, min(math.MaxInt32, amount))))
}

// The nearest contact determines the whole step, including a
// deflection. A trident can keep moving after its one body hit.
func (s *Server) shaftImpact(e *Entity, kind string, ox, oy, oz float64) bool {
	target, player := s.firstProjectileBody(e, ox, oy, oz, true)
	if target == nil && player == nil {
		return false
	}
	at := [3]float64{e.X, e.Y, e.Z}
	if target != nil {
		name, _ := EntityTypeName(target.Type)
		if target.ID != e.LastDeflectedBy && entityTypeInTag(name, "deflects_projectiles") {
			e.reboundShaftAt(kind, at, .5)
			e.LastDeflectedBy = target.ID
			s.playSoundEntity(e.Dim, target.ID, 199, 5, 1, 1, nil)
			return true
		}
		if entityTypeInTag(name, "redirectable_projectile") {
			s.deflectRedirectable(e, target)
			if kind == "trident" {
				e.tridentDealt = true
			}
			e.reboundShaftAt(kind, at, .1)
			return true
		}
	}
	damageType := "arrow"
	if kind == "trident" {
		damageType = "trident"
		e.tridentDealt = true
	}
	shooter := s.sessionByEntityID(e.arrowShooter)
	damage := e.shaftDamage()
	var accepted bool
	if player != nil {
		accepted = s.shaftHitsPlayer(e, player, shooter, damageType, damage)
	} else {
		accepted = s.shaftHitsMob(e, target, shooter, damageType, damage)
	}
	if d := s.dimensionByName(e.Dim); d != nil {
		s.emitGameEvent(d, "projectile_land", e.X, e.Y, e.Z, nil, "")
	}
	if kind == "trident" {
		if accepted {
			s.channelingStrike(e.arrowShooter, e, e.X, e.Y, e.Z)
		}
		e.reboundShaftAt(kind, at, .1)
		s.playSoundSrc(e.Dim, e.X, e.Y, e.Z, 1625, 6, 1, 1, nil)
	} else if !accepted {
		e.reboundShaftAt(kind, at, .1)
	} else {
		s.playSoundSrc(e.Dim, e.X, e.Y, e.Z, 85, 6, 1, 1.2/(rand.Float32()*.2+.9), nil)
		s.entities.Remove(e.ID)
		s.broadcastEntityRemove([]int32{e.ID})
	}
	return true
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
