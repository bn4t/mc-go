package conformance

import (
	"encoding/binary"
	"math"
)

// MinecartMovement is a 26.2 move_minecart_along_track payload.
type MinecartMovement struct {
	EntityID int32
	Steps    []MinecartStep
}

// MinecartStep carries absolute coordinates, velocity, packed rotation angles
// and the interpolation weight for one step.
type MinecartStep struct {
	Position [3]float64
	Velocity [3]float64
	Yaw      byte
	Pitch    byte
	Weight   float32
}

// DecodeMinecartMovement decodes a complete 26.2 movement body from a world
// with the minecart_improvements feature enabled.
func DecodeMinecartMovement(body []byte) (MinecartMovement, error) {
	const stepSize = 54
	f := bodyFields(body)
	entityID, count := f.integer(), f.count()
	if int(count) > f.r.Len()/stepSize {
		f.fail("minecart step count exceeds complete steps in packet")
	}
	data := f.fixed(int(count) * stepSize)
	if err := f.complete(); err != nil {
		return MinecartMovement{}, err
	}
	out := MinecartMovement{EntityID: entityID, Steps: make([]MinecartStep, count)}
	for i := range out.Steps {
		b := data[i*stepSize : (i+1)*stepSize]
		step := &out.Steps[i]
		for axis := range 3 {
			step.Position[axis] = math.Float64frombits(binary.BigEndian.Uint64(b[8*axis:]))
			step.Velocity[axis] = math.Float64frombits(binary.BigEndian.Uint64(b[24+8*axis:]))
		}
		step.Yaw, step.Pitch = b[48], b[49]
		step.Weight = math.Float32frombits(binary.BigEndian.Uint32(b[50:]))
	}
	return out, nil
}
