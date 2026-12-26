package server

import (
	"math"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
)

// The six rotation entries are ordered by their metadata indices.
// Nil is the neutral pose. Loaded poses are immutable so a tracker
// snapshot can retain the previous values across an entity data edit.
type standPose [6][3]float32

var standLimbs = [6]string{"Head", "Body", "LeftArm", "RightArm", "LeftLeg", "RightLeg"}
var standDefault = standPose{
	{}, {}, {-10, 0, -10}, {-15, 0, 10}, {-1, 0, -1}, {1, 0, 1},
}

func (pose *standPose) limb(i int) [3]float32 {
	if pose == nil {
		return standDefault[i]
	}
	return pose[i]
}

// A wrapped negative multiple of 360 retains its sign on the wire.
// Its saved float tag is canonical zero.
func sameStandAngle(a, b [3]float32) bool {
	for i, v := range a {
		if math.Float32bits(v) != math.Float32bits(b[i]) {
			return false
		}
	}
	return true
}

func (e *Entity) loadStandPose(value any) {
	fields, ok := value.(map[string]any)
	if !ok {
		return
	}
	next := standDefault
	changed, custom := false, false
	for i, key := range standLimbs {
		if v, ok := nbtNumericTriple(fields[key]); ok {
			for j, n := range v {
				f := float32(n)
				if f == 0 || math.IsNaN(float64(f)) || math.IsInf(float64(f), 0) {
					f = 0
				}
				next[i][j] = float32(math.Mod(float64(f), 360))
			}
		}
		changed = changed || !sameStandAngle(next[i], e.standPose.limb(i))
		custom = custom || !sameStandAngle(next[i], standDefault[i])
	}
	if changed {
		e.standPose = nil
		if custom {
			e.standPose = &next
		}
		e.MetaDirty = true
	}
}

func (p *standPose) save() map[string]any {
	out := map[string]any{}
	if p != nil {
		for i, key := range standLimbs {
			v := p[i]
			if sameStandAngle(v, standDefault[i]) {
				continue
			}
			for j, a := range v {
				if a == 0 {
					v[j] = 0
				}
			}
			out[key] = nbt.List{Elem: nbt.TagFloat, Items: []any{v[0], v[1], v[2]}}
		}
	}
	return out
}

func (p *standPose) writeChanges(b *protocol.Buffer, last *standPose) {
	if p == last {
		return
	}
	for i := range standLimbs {
		v := p.limb(i)
		if sameStandAngle(v, last.limb(i)) {
			continue
		}
		b.Byte(byte(16 + i))
		b.Byte(9)
		for _, a := range v {
			b.Float(a)
		}
	}
}
