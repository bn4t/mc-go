package server

import (
	"math"
	"math/rand"
	"strings"

	"mc-go/internal/world"
)

// damageExperienceOrb applies ExperienceOrb.hurtServer semantics: base
// invulnerability checks (no mob_griefing or item resistance gate, and no
// entity_damage game event), float32 subtraction with Java f2i truncation,
// and discard when health reaches <= 0.
func (s *Server) damageExperienceOrb(e *Entity, amount float32, kind string, cause int32) bool {
	if current, ok := s.entities.GetPtr(e.ID); !ok || current != e {
		return false
	}
	creative := false
	if p := s.sessionByEntityID(cause); p != nil {
		creative = p.mode() == GameModeCreative
	}
	if e.Invulnerable && !damageTypeBypassesInvulnerability(kind) && !creative {
		return false
	}
	e.HurtMarked = true
	v := float32(e.OrbHP) - amount
	switch {
	case math.IsNaN(float64(v)):
		e.OrbHP = 0
	case v >= 2147483648:
		e.OrbHP = math.MaxInt32
	case v <= -2147483648:
		e.OrbHP = math.MinInt32
	default:
		e.OrbHP = int32(v)
	}
	if e.OrbHP <= 0 {
		s.entities.Remove(e.ID)
		s.broadcastEntityRemoveIn(e.Dim, nil, []int32{e.ID})
	}
	return true
}

// blastExperienceOrbs applies explosion damage and radial knockback to a
// pre-blast snapshot of experience orbs. ExperienceOrb inherits Entity's
// ignoreExplosion() == false and has a 0.5x0.5x0.5 box with eye height 0.425.
func (s *Server) blastExperienceOrbs(src explosionSource, blast blastForce, orbs []*Entity) {
	if blast.reach <= 0 || len(orbs) == 0 {
		return
	}
	cause := src.damage.cause
	if src.entity != nil && src.entity.arrowShooter != 0 {
		cause = src.entity.arrowShooter
	}
	const orbEyeHeight = float64(float32(0.425))
	for _, e := range orbs {
		if _, ok := s.entities.GetPtr(e.ID); !ok {
			continue
		}
		box := cellBox{e.X - 0.25, e.Y, e.Z - 0.25, e.X + 0.25, e.Y + 0.5, e.Z + 0.25}
		impact, kb, ok := blast.impulse([3]float64{e.X, e.Y, e.Z}, e.Y+orbEyeHeight, 0, box)
		if !ok {
			continue
		}
		damage := float32(float64((float64(impact*impact)+impact)/2*7*blast.reach) + 1)
		s.damageExperienceOrb(e, damage, src.damage.typeName, cause)
		if _, ok := s.entities.GetPtr(e.ID); !ok {
			continue
		}
		e.MotionX += kb[0]
		e.MotionY += kb[1]
		e.MotionZ += kb[2]
		e.NeedsSync = true
		body := encodeEntityMotion(e.ID, e.MotionX, e.MotionY, e.MotionZ)
		s.sessions.Range(func(_, v any) bool {
			p := v.(*Session)
			if p.state.Load() == StatePlay && p.dimName() == e.Dim {
				_ = p.write(p.ids().PlaySetEntityMotion, body)
			}
			return true
		})
	}
}

// orbBaseTick runs the Entity.baseTick duties that precede ExperienceOrb
// movement: runtime tick counter, periodic on-fire damage when outside lava,
// shared on-fire flag sync, and below-world void discard. Returns false if
// the orb was removed during this pass.
func (s *Server) orbBaseTick(e *Entity, d *dimension, w *world.World) bool {
	e.TickCount++
	if e.FireTicks > 0 {
		_, inLava, _, _, _, _ := entityFluidScan(w, e.X, e.Y, e.Z, 0.25, 0.5, fluidLava)
		if e.FireTicks%20 == 0 && !inLava {
			s.damageExperienceOrb(e, 1, "on_fire", 0)
		}
		if _, ok := s.entities.GetPtr(e.ID); !ok {
			return false
		}
		e.FireTicks--
		s.broadcastMobSharedFlags(e.ID, e.FireTicks > 0, e.GlowUntil > s.gameTime())
	}
	if d != nil && e.Y < float64(d.minY-64) {
		s.entities.Remove(e.ID)
		s.broadcastEntityRemoveIn(e.Dim, nil, []int32{e.ID})
		return false
	}
	return true
}

// orbLavaBounce applies ExperienceOrb.tick's lava fluid hop when the orb's
// block position contains lava.
func orbLavaBounce(e *Entity, w *world.World) {
	pos := world.Pos{X: int(math.Floor(e.X)), Y: int(math.Floor(e.Y)), Z: int(math.Floor(e.Z))}
	if bn, ok := world.StateOwner(w.GetBlock(pos)); ok && strings.TrimPrefix(bn, "minecraft:") == "lava" {
		e.MotionX = float64((rand.Float32() - rand.Float32()) * 0.2)
		e.MotionY = 0.20000000298023224
		e.MotionZ = float64((rand.Float32() - rand.Float32()) * 0.2)
	}
}
