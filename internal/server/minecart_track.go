package server

import (
	"math"

	"mc-go/internal/protocol"
)

type minecartTrackStep struct {
	position [3]float64
	velocity [3]float64
	yaw      byte
	pitch    byte
	weight   float32
}

func minecartTrackState(cart *Entity) minecartTrackStep {
	return minecartTrackStep{
		position: [3]float64{cart.X, cart.Y, cart.Z},
		velocity: [3]float64{cart.MotionX, cart.MotionY, cart.MotionZ},
		yaw:      angleByte(cart.Yaw),
		pitch:    angleByte(cart.Pitch),
		weight:   1,
	}
}

func (cart *Entity) recordMinecartTrackStep(before minecartTrackStep) {
	step := minecartTrackState(cart)
	dx := step.position[0] - before.position[0]
	dy := step.position[1] - before.position[1]
	dz := step.position[2] - before.position[2]
	distanceSquared := float64(dx*dx) + float64(dy*dy) + float64(dz*dz)
	if distanceSquared <= 1e-12 && step.yaw == before.yaw && step.pitch == before.pitch {
		dvx := step.velocity[0] - before.velocity[0]
		dvy := step.velocity[1] - before.velocity[1]
		dvz := step.velocity[2] - before.velocity[2]
		if float64(dvx*dvx)+float64(dvy*dvy)+float64(dvz*dvz) <= 1e-7 {
			return
		}
	}
	if distanceSquared > 1e-12 {
		step.weight = float32(math.Sqrt(distanceSquared))
	}
	cart.minecartTrackSteps = append(cart.minecartTrackSteps, step)
}

func (s *Server) sendMinecartTrack(cart *Entity, fallback bool) {
	steps := cart.minecartTrackSteps
	if len(steps) == 0 {
		if !fallback {
			return
		}
		steps = []minecartTrackStep{minecartTrackState(cart)}
	}
	var body protocol.Buffer
	body.VarInt(cart.ID)
	body.VarInt(int32(len(steps)))
	for _, step := range steps {
		for _, value := range step.position {
			body.Double(value)
		}
		for _, value := range step.velocity {
			body.Double(value)
		}
		body.Byte(step.yaw)
		body.Byte(step.pitch)
		body.Float(step.weight)
	}
	s.forEachEntityTracker(cart, func(sess *Session) {
		if sess.ver.Protocol == ProtocolVersion {
			_ = sess.write(sess.ids().PlayMoveMinecart, body.Bytes())
		}
	})
	cart.minecartTrackSteps = cart.minecartTrackSteps[:0]
}
