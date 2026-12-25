package server

// Beacons scan their columns incrementally. Once every 80 ticks the
// last complete scan controls the pyramid check, sound and effects.
// An obstruction suspends this check without clearing the saved level.

import (
	"math"
	"strings"

	"mc-go/internal/protocol"
	"mc-go/internal/world"
)

// beaconBaseBlocks mirrors data/minecraft/tags/block/beacon_base_blocks.json.
var beaconBaseBlocks = map[string]bool{
	"iron_block":      true,
	"gold_block":      true,
	"diamond_block":   true,
	"emerald_block":   true,
	"netherite_block": true,
}

// The current scan and last completed result are transient. Only the
// powers and derived level are visible in the block entity's data.
type beaconEnt struct {
	levels             int
	primary, secondary string
	beamVisible        bool
	scanOffset         int
}

// beaconEffectTiers is vanilla BEACON_EFFECTS: the pyramid tier
// (1..4) that unlocks each power.
var beaconEffectTiers = [][]string{
	{"speed", "haste"},
	{"resistance", "jump_boost"},
	{"strength"},
	{"regeneration"},
}

// beaconRequiredLevels is BeaconBlockEntity.getRequiredLevelsFor: the
// 1-based tier an effect needs, 0 for an empty selection, and an
// unreachable level for an effect the beacon cannot supply.
func beaconRequiredLevels(name string) int {
	if name == "" {
		return 0
	}
	for i, tier := range beaconEffectTiers {
		for _, e := range tier {
			if e == name {
				return i + 1
			}
		}
	}
	return math.MaxInt32
}

// validateBeaconEffects mirrors BeaconBlockEntity.validateEffects, the
// gate BeaconMenu.updateEffects runs before committing a selection:
// any secondary needs a maxed pyramid, each effect's tier must fit the
// level, the primary can never be a tier-4 power, and a tier-1..3
// secondary must boost the primary by matching it.
func validateBeaconEffects(primary, secondary string, levels int) bool {
	if secondary != "" && levels < 4 {
		return false
	}
	reqP, reqS := beaconRequiredLevels(primary), beaconRequiredLevels(secondary)
	if reqP > levels || reqS > levels {
		return false
	}
	if reqP >= 4 {
		return false
	}
	if reqS != 0 && reqS < 4 && primary != secondary {
		return false
	}
	return true
}

// A saved beacon accepts the six supported powers independently.
// Menu tier and pairing rules apply only to a player's selection.
// Levels is derived from the live pyramid. Loading never replaces
// an existing scan, and a cold beacon starts unscanned.
func (s *Server) restoreBeacon(d *dimension, pos world.Pos, fields map[string]any) {
	block := d.w.GetBlock(pos)
	if !isBlockNamed(block, "beacon") {
		return
	}
	s.ensureContainer(d, pos, block)
	s.syncBeacon(d, pos, block)
	effect := func(value any) string {
		raw, _ := value.(string)
		name := strings.TrimPrefix(raw, "minecraft:")
		if beaconRequiredLevels(name) > 4 {
			return ""
		}
		return name
	}
	be := d.beacons[pos]
	be.primary = effect(fields["primary_effect"])
	be.secondary = effect(fields["secondary_effect"])
	restoreContainerName(d, pos, fields["CustomName"])
}

func writeBeaconFields(m map[string]any, d *dimension, pos world.Pos) {
	m["Levels"] = int32(0)
	if be := d.beacons[pos]; be != nil {
		m["Levels"] = int32(be.levels)
		if be.primary != "" {
			m["primary_effect"] = "minecraft:" + be.primary
		}
		if be.secondary != "" {
			m["secondary_effect"] = "minecraft:" + be.secondary
		}
	}
	if name := d.beNames[pos]; name != nil {
		m["CustomName"] = name
	}
}

// syncBeacon keeps the dimension's beacon set in step with a block
// write, sharing the syncBlockEntities call path.
func (s *Server) syncBeacon(d *dimension, pos world.Pos, blk world.Block) {
	name, _ := world.StateOwner(blk)
	if name == "beacon" {
		if d.beacons == nil {
			d.beacons = map[world.Pos]*beaconEnt{}
		}
		if _, ok := d.beacons[pos]; !ok {
			d.beacons[pos] = &beaconEnt{}
		}
		return
	}
	if _, ok := d.beacons[pos]; ok {
		delete(d.beacons, pos)
		s.blockSoundAt(d, pos, "block.beacon.deactivate", 1, 1)
	}
}

func (s *Server) beaconTickStep() {
	refresh := s.gameTime()%80 == 0
	for _, d := range s.dims {
		for pos, be := range d.beacons {
			previous := be.levels
			if refresh && be.beamVisible {
				be.levels = s.beaconBaseDepth(d, pos)
				if be.levels > 0 {
					s.beaconApplyEffects(d, pos, be)
					s.blockSoundAt(d, pos, "block.beacon.ambient", 1, 1)
				}
			}
			// Activation and deactivation are only announced on a tick
			// that also completes a column scan. A later tick never replays
			// a missed transition.
			if s.scanBeaconBeam(d, pos, be) {
				switch {
				case previous == 0 && be.levels > 0:
					s.blockSoundAt(d, pos, "block.beacon.activate", 1, 1)
					s.fireConstructBeaconNear(d, pos, be.levels)
				case previous > 0 && be.levels == 0:
					s.blockSoundAt(d, pos, "block.beacon.deactivate", 1, 1)
				}
			}
			if previous != be.levels {
				s.beaconPropsChanged(d, pos)
			}
		}
	}
}

// scanBeaconBeam checks up to ten cells including the beacon and
// the first cell above WORLD_SURFACE's highest non-air block. A
// blocker ends the scan immediately. Incomplete work keeps the
// previous visibility until the next completed scan.
func (s *Server) scanBeaconBeam(d *dimension, pos world.Pos, be *beaconEnt) bool {
	top, _, _ := s.spawnColumnHeights(d, pos.X, pos.Z)
	start := pos
	start.Y += be.scanOffset
	var column [10]world.Block
	cells := column[:min(len(column), max(0, top-start.Y+1))]
	d.w.ReadColumn(start, cells)
	for _, b := range cells {
		if lightOpacity(b) >= 15 && !isBlockNamed(b, "bedrock") {
			be.scanOffset = 0
			be.beamVisible = false
			return true
		}
	}
	if start.Y+len(cells) <= top {
		be.scanOffset += len(cells)
		return false
	}
	be.scanOffset = 0
	be.beamVisible = true
	return true
}

// beaconApplyEffects is BeaconBlockEntity.applyEffects on the 80-tick
// rescan cadence: every player inside the power box gets the chosen
// primary re-applied, and at level 4 a distinct secondary alongside it.
// The box is the block pos inflated by levels*10+10 then stretched to
// the top of the world, so a player anywhere above the beacon but not
// deeper than the base is in range. Duration is (9+levels*2)*20 ticks —
// long enough to bridge the 80-tick gap — and the amplifier climbs to 1
// only when the secondary slot boosts the same effect on a maxed
// pyramid.
func (s *Server) beaconApplyEffects(d *dimension, pos world.Pos, be *beaconEnt) {
	if be.primary == "" {
		return
	}
	pid, ok := MobEffectID(be.primary)
	if !ok {
		return
	}
	duration := int32((9 + be.levels*2) * 20)
	dist := float64(be.levels*10 + 10)
	amp := int32(0)
	if be.levels >= 4 && be.secondary == be.primary {
		amp = 1
	}
	sid, hasSec := int32(0), false
	if be.levels >= 4 && be.secondary != "" && be.secondary != be.primary {
		if id, ok := MobEffectID(be.secondary); ok {
			sid, hasSec = id, true
		}
	}
	xMin, xMax := float64(pos.X)-dist, float64(pos.X)+1+dist
	zMin, zMax := float64(pos.Z)-dist, float64(pos.Z)+1+dist
	yMin, yMax := float64(pos.Y)-dist, float64(pos.Y)+1+dist+float64(d.height)
	s.sessions.Range(func(_, v any) bool {
		sess := v.(*Session)
		if sess.state.Load() != StatePlay || !sess.spawned.Load() || sess.dimName() != d.name {
			return true
		}
		x, y, z, _, _, _ := sess.Pos()
		if x < xMin || x > xMax || z < zMin || z > zMax || y < yMin || y > yMax {
			return true
		}
		// A first application requests blending as well as ambient,
		// visible particles and icon. Refresh clears the blend bit.
		s.applyMobEffectWire(sess, pid, amp, duration, false, 0x0f)
		if hasSec {
			s.applyMobEffectWire(sess, sid, 0, duration, false, 0x0f)
		}
		return true
	})
}

// Beacon power and level changes are shared across the open menus at
// one position. The payment and last delivered values are per viewer.
func (s *Server) beaconPropsChanged(d *dimension, pos world.Pos) {
	s.sessions.Range(func(_, v any) bool {
		sess := v.(*Session)
		if sess.state.Load() != StatePlay {
			return true
		}
		sess.windowMu.Lock()
		w := sess.window
		sess.windowMu.Unlock()
		if w == nil || w.container == nil || w.container.spec.menu != menuBeacon || w.dim != d || w.pos != pos {
			return true
		}
		s.sendBeaconProperties(sess, w)
		return true
	})
}

// sendBeaconProperties pushes the beacon menu's data slots —
// levels, primary, secondary — each effect the mob-effect registry
// id + 1, 0 marking "no effect" (BeaconMenu.encodeEffect).
func (s *Server) sendBeaconProperties(sess *Session, w *openWindow) {
	be := w.dim.beacons[w.pos]
	props := [3]int32{}
	if be != nil {
		props[0] = int32(be.levels)
		if id, ok := MobEffectID(be.primary); ok {
			props[1] = id + 1
		}
		if id, ok := MobEffectID(be.secondary); ok {
			props[2] = id + 1
		}
	}
	for i, v := range props {
		if w.beaconProperties == nil || w.beaconProperties[i] != v {
			s.sendContainerProperty(sess, w.id, int16(i), v)
		}
	}
	if w.beaconProperties == nil {
		w.beaconProperties = new([3]int32)
	}
	*w.beaconProperties = props
}

func beaconMenuStillValid(sess *Session, w *openWindow) bool {
	return w.dim == sess.dimension() && withinPlayerBlockInteractionRange(sess, w.pos, 4) &&
		isBlockNamed(w.dim.w.GetBlock(w.pos), "beacon")
}

// The common menu cleanup already handled the cursor. An unused
// payment always leaves as an item, including a normal client close.
func (s *Server) closeBeaconMenu(sess *Session, w *openWindow) {
	w.dim.containers.mu.Lock()
	st := w.container.slots[beaconPayment]
	w.container.slots[beaconPayment] = ItemStack{}
	w.dim.containers.mu.Unlock()
	if !st.Empty() {
		s.tossMenuRemainder(sess, st)
	}
}

// beaconBaseDepth counts the contiguous complete pyramid layers under
// the beacon: layer i is the (2i+1)×(2i+1) square of base blocks at
// pos.Y-i, i=1..4.
func (s *Server) beaconBaseDepth(d *dimension, pos world.Pos) int {
	depth := 0
	for i := 1; i <= 4; i++ {
		y := pos.Y - i
		ok := true
		for dx := -i; dx <= i && ok; dx++ {
			for dz := -i; dz <= i && ok; dz++ {
				b := d.w.GetBlock(world.Pos{X: pos.X + dx, Y: y, Z: pos.Z + dz})
				name, _ := world.StateOwner(b)
				if !beaconBaseBlocks[name] {
					ok = false
				}
			}
		}
		if !ok {
			break
		}
		depth = i
	}
	return depth
}

// fireConstructBeaconNear grants construct_beacon(level) to every
// player inside vanilla's activation box around the beacon: x/z ±10,
// y from pos.Y-9 to pos.Y+5 (the AABB corner at pos.Y-4 inflated by 5).
func (s *Server) fireConstructBeaconNear(d *dimension, pos world.Pos, levels int) {
	s.sessions.Range(func(_, v any) bool {
		sess := v.(*Session)
		if sess.state.Load() != StatePlay || !sess.spawned.Load() || sess.dimName() != d.name {
			return true
		}
		x, y, z, _, _, _ := sess.Pos()
		if x >= float64(pos.X-10) && x <= float64(pos.X+10) &&
			z >= float64(pos.Z-10) && z <= float64(pos.Z+10) &&
			y >= float64(pos.Y-9) && y <= float64(pos.Y+5) {
			s.fireConstructBeacon(sess, levels)
		}
		return true
	})
}

// playSoundIn broadcasts a positioned block sound (SoundSource.BLOCKS)
// to every play session in the dimension at pitch 1. playSoundInPitch
// is the same emit with an explicit pitch (the UI-take sounds roll
// rand*0.1+0.9). The wire sound_event value is the registry protocol
// id + 1 — the holder encoding reserves 0 for an inline event — same
// convention as broadcastAttackSound.
func (s *Server) playSoundIn(dim string, pos world.Pos, soundID int32) {
	s.playSoundInPitch(dim, pos, soundID, 1)
}

func (s *Server) playSoundInPitch(dim string, pos world.Pos, soundID int32, pitch float32) {
	var b protocol.Buffer
	b.VarInt(soundID + 1)
	b.VarInt(4) // SoundSource.BLOCKS
	b.Int(int32(pos.X * 8))
	b.Int(int32(pos.Y * 8))
	b.Int(int32(pos.Z * 8))
	b.Float(1)
	b.Float(pitch)
	b.Long(0)
	body := b.Bytes()
	s.sessions.Range(func(_, v any) bool {
		other := v.(*Session)
		if other.state.Load() != StatePlay || !other.spawned.Load() || other.dimName() != dim {
			return true
		}
		_ = other.write(other.ids().PlaySound, body)
		return true
	})
}
