package server

import (
	"fmt"
	"slices"

	"mc-go/internal/protocol"
	"mc-go/internal/world"
)

func (s *Server) highlightTestPosition(actor, variable string) reply {
	source := s.commandSourceSnapshot(actor)
	if source.executor == nil || source.executor.sess == nil {
		return componentReply(commandError("permissions.requires.player"))
	}
	player := source.executor.sess
	x, y, z, yaw, pitch, _ := player.Pos()
	from := [3]float64{x, y + s.commandSourceEyeHeight(source.executor), z}
	v := viewVector(pitch, yaw)
	to := [3]float64{from[0] + float64(v[0]*10), from[1] + float64(v[1]*10), from[2] + float64(v[2]*10)}
	hit := s.levelClip(player.dimension(), from, to, clipFluidNone).pos

	origin, test, ok := s.containingTestInstance(source.dim, hit)
	if !ok {
		return componentReply(commandError("commands.test.error.no_test_containing_pos", int32(hit.X), int32(hit.Y), int32(hit.Z)))
	}
	dx, dy, dz := int32(hit.X-origin.X), int32(hit.Y-origin.Y), int32(hit.Z-origin.Z)
	var body protocol.Buffer
	body.Position(int32(hit.X), int32(hit.Y), int32(hit.Z))
	body.Position(dx, dy, dz)
	if test == "" {
		test = translatePlain("test_instance_block.invalid_test", nil)
	}
	coords := translatable("commands.test.coordinates", dx, dy, dz)
	coords.color, coords.bold = "green", true
	coords.hover = map[string]any{"action": "show_text", "value": translatable("commands.test.coordinates.copy").nested()}
	coords.copyTo = fmt.Sprintf("final BlockPos %s = new BlockPos(%d, %d, %d);", variable, dx, dy, dz)
	out := componentReply(translatable("commands.test.relative_position", test, coords))
	out.result, out.hasResult = 1, true
	sendHighlight := func() {
		_ = player.write(player.ids().PlayGameTestHighlightPos, body.Bytes())
	}
	// Redirected player feedback is delivered when its command
	// result is published. Keep the highlight behind that feedback.
	if frame := s.commandFrame(actor); frame == nil || frame.playerFeedback != nil {
		out.afterFeedback = sendHighlight
	} else {
		sendHighlight()
	}
	return out
}

func (s *Server) containingTestInstance(d *dimension, hit world.Pos) (origin world.Pos, test string, ok bool) {
	if d == nil {
		return
	}
	// The first containing point of interest wins. Position order
	// across sections takes precedence over distance to the hit.
	var bestSection world.Pos
	var bestBucket uint32
	for section, group := range d.testPoints {
		if ok && testSectionBefore(bestSection, section) {
			continue
		}
		for _, pos := range group.points {
			bucket := testPointBucket(pos, group.width)
			if ok && section == bestSection && bucket >= bestBucket {
				continue
			}
			entity := d.genericBE[pos]
			if entity == nil || entity.id != testInstanceBlockEntityID {
				continue
			}
			dx, dy, dz := hit.X-pos.X, hit.Y-pos.Y, hit.Z-pos.Z
			if dx*dx+dy*dy+dz*dz > 250*250 {
				continue
			}
			data, valid := testInstanceDataFromNative(entity.fields["data"])
			if !valid {
				continue
			}
			definition := s.testInstanceDefinition(data.test)
			padding, _ := nbtCodecInt(definition["padding"])
			for rotation, name := range testInstanceRotations {
				if definition["rotation"] == name {
					data.rotation = (data.rotation + int32(rotation)) % 4
					break
				}
			}
			padded := world.Pos{X: pos.X + int(padding), Y: pos.Y + int(padding), Z: pos.Z + int(padding)}
			low, high, _ := testInstanceFootprint(padded, data)
			if hit.X < low.X || hit.X > high.X || hit.Y < low.Y || hit.Y > high.Y || hit.Z < low.Z || hit.Z > high.Z {
				continue
			}
			origin = world.Pos{X: padded.X, Y: padded.Y + 1, Z: padded.Z + 1}
			bestSection, bestBucket, test, ok = section, bucket, data.test, true
		}
	}
	return
}

// Point lookup visits chunk rows, then columns, then vertical sections.
// Within a bucket, the earlier insertion wins. Removing a point does
// not shrink the lookup table, even when the section becomes empty.
type testPointSection struct {
	points []world.Pos
	width  int
}

func testSectionBefore(a, b world.Pos) bool {
	if a.Z != b.Z {
		return a.Z < b.Z
	}
	if a.X != b.X {
		return a.X < b.X
	}
	return a.Y < b.Y
}

// Use the spread hash of the controller coordinates at the section's
// current table width. Negative positions wrap in the 32-bit hash.
func testPointBucket(p world.Pos, width int) uint32 {
	h := uint32((p.Y+p.Z*31)*31 + p.X)
	return (h ^ (h >> 16)) & uint32(width-1)
}

func testPointSectionAt(pos world.Pos) world.Pos {
	return world.Pos{X: pos.X >> 4, Y: pos.Y >> 4, Z: pos.Z >> 4}
}

func (d *dimension) addTestPoint(pos world.Pos) {
	key := testPointSectionAt(pos)
	if d.testPoints == nil {
		d.testPoints = make(map[world.Pos]*testPointSection)
	}
	group := d.testPoints[key]
	if group == nil {
		group = &testPointSection{}
		d.testPoints[key] = group
	}
	// A ninth point sharing a bucket expands a small table even
	// before the section reaches its normal occupancy threshold.
	if width := hashMapCap(len(group.points) + 1); width > group.width {
		group.width = width
	} else if group.width < 64 && len(group.points) >= 8 {
		bucket := testPointBucket(pos, group.width)
		matches := 0
		for _, other := range group.points {
			if testPointBucket(other, group.width) == bucket {
				matches++
				if matches == 8 {
					group.width *= 2
					break
				}
			}
		}
	}
	group.points = append(group.points, pos)
}

func (d *dimension) removeTestPoint(pos world.Pos) {
	key := testPointSectionAt(pos)
	group := d.testPoints[key]
	if group == nil {
		return
	}
	if i := slices.Index(group.points, pos); i >= 0 {
		group.points = slices.Delete(group.points, i, i+1)
	}
	if len(group.points) == 0 {
		if group.width == 16 {
			delete(d.testPoints, key)
		} else {
			group.points = nil
		}
	}
}
