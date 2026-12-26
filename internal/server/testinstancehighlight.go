package server

import (
	"fmt"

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
	to := [3]float64{from[0] + v[0]*10, from[1] + v[1]*10, from[2] + v[2]*10}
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
	bestDistance := 250 * 250
	var bestPos world.Pos
	for pos, entity := range d.genericBE {
		if entity.id != testInstanceBlockEntityID {
			continue
		}
		dx, dy, dz := hit.X-pos.X, hit.Y-pos.Y, hit.Z-pos.Z
		distance := dx*dx + dy*dy + dz*dz
		if distance > bestDistance || distance == bestDistance && ok && !testPositionLess(pos, bestPos) {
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
		bestPos, bestDistance, test, ok = pos, distance, data.test, true
	}
	return
}

func testPositionLess(a, b world.Pos) bool {
	if a.X != b.X {
		return a.X < b.X
	}
	if a.Y != b.Y {
		return a.Y < b.Y
	}
	return a.Z < b.Z
}
