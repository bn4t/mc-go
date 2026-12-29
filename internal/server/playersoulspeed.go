package server

import "mc-go/internal/world"

const soulSpeedModifier = "minecraft:enchantment.soul_speed/feet"

type soulSpeedState struct {
	cell   world.Pos
	level  int32
	active bool
}

// Evaluate location effects on block changes and equipment replacement.
// Landing in the same cell does not itself end an airborne bonus.
func (player *Entity) updateSoulSpeed(sess *Session, boots ItemStack, changed bool) {
	state := &player.playerSoulSpeed
	if changed {
		state.level = boots.enchLevel("soul_speed")
	}
	if state.level <= 0 && !state.active {
		return
	}
	x, y, z, _, _, ground := sess.Pos()
	cell := world.Pos{X: floor(x), Y: floor(y), Z: floor(z)}
	if !changed && cell == state.cell {
		return
	}
	state.cell = cell
	active := state.level > 0 && !sess.flying && sess.riding.Load() == 0
	if active && (changed || !state.active || ground) {
		support := cell
		support.Y = floor(y - .5)
		active = blockTagHas("soul_speed_blocks", blockName(sess.world().GetBlock(support)))
	}
	if active == state.active && !(changed && active) {
		return
	}
	state.active = active
	if !active {
		for _, name := range []string{"movement_speed", "movement_efficiency"} {
			delete(player.AttrMods[name], soulSpeedModifier)
			player.markAttrDirty(name)
		}
		return
	}
	speed := float32(.0405) + float32(float32(state.level-1)*float32(.0105))
	player.setEquipmentModifier("movement_speed", soulSpeedModifier, float64(speed))
	player.setEquipmentModifier("movement_efficiency", soulSpeedModifier, 1)
}
