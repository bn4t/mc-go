package server

import (
	"math"
	"strings"

	"mc-go/internal/protocol"
	"mc-go/internal/world"
)

// isBedBlock reports whether a block state is any of the 16 beds —
// vanilla's BedBlock shares one class, keyed by name suffix.
func isBedBlock(b world.Block) bool {
	name, ok := world.StateOwner(b)
	return ok && strings.HasSuffix(name, "_bed")
}

// bedFacingRel steps pos one block in a bed's facing direction —
// the direction from the foot half toward the head half.
func bedFacingRel(pos world.Pos, facing string) world.Pos {
	switch facing {
	case "north":
		pos.Z--
	case "south":
		pos.Z++
	case "west":
		pos.X--
	case "east":
		pos.X++
	}
	return pos
}

func (s *Server) swingRespawnBlock(sess *Session) {
	// The interaction and result echo each send a swing.
	for range 2 {
		s.sendEntityAnimation(nil, sess.entityID.Load(), animSwingMainArm, sess.ver.Protocol == ProtocolVersion)
	}
}

// useBed handles a right-click on a bed. Vanilla's chain is
// BedBlock.useWithoutItem: a foot click redirects to the head and a
// missing head consumes silently; an occupied head shows the
// "bed.occupied" action bar. A usable Overworld bed records the spawn
// before checking the sleep window. On success the server broadcasts the
// arm swing and sleeping pose, marks both bed halves occupied, snaps the
// player to the head of the bed, and awards the sleep criterion.
func (s *Server) useBed(sess *Session, clicked world.Pos) {
	d := sess.dimension()
	cur := d.w.GetBlock(clicked)
	facing, _ := world.StateProperty(cur, "facing")
	part, _ := world.StateProperty(cur, "part")
	head, foot := clicked, clicked
	if part == "foot" {
		head = bedFacingRel(clicked, facing)
	} else {
		foot = bedFacingRel(clicked, bedFacingOpposite(facing))
	}
	headB := d.w.GetBlock(head)
	if !isBedBlock(headB) {
		return
	}
	// Outside the Overworld even an occupied or unpaired head
	// explodes. A foot needs the head to establish the blast centre.
	if d.name != dimOverworld {
		s.setNaturalBlock(d, head, world.Air)
		if isBedBlock(d.w.GetBlock(foot)) {
			s.setNaturalBlock(d, foot, world.Air)
		}
		s.explodeRespawnBlock(d, head, false)
		s.swingRespawnBlock(sess)
		return
	}
	if !isBedBlock(d.w.GetBlock(foot)) {
		return
	}
	if occ, _ := world.StateProperty(headB, "occupied"); occ == "true" {
		s.sendActionBar(sess, component{translate: "block.minecraft.bed.occupied"})
		s.swingRespawnBlock(sess)
		return
	}
	if sess.dead || sess.sleeping.Load() {
		s.swingRespawnBlock(sess)
		return
	}
	x, y, z, yaw, pitch, og := sess.Pos()
	if !withinBedReach(head, x, y, z) && !withinBedReach(foot, x, y, z) {
		s.sendActionBar(sess, component{translate: "block.minecraft.bed.too_far_away"})
		s.swingRespawnBlock(sess)
		return
	}
	if suffocatingBlocks[bstate(d.w.GetBlock(posAbove(head, 1)))] ||
		suffocatingBlocks[bstate(d.w.GetBlock(posAbove(foot, 1)))] {
		s.sendActionBar(sess, component{translate: "block.minecraft.bed.obstructed"})
		s.swingRespawnBlock(sess)
		return
	}
	point := playerRespawnPoint{Dimension: d.name, Pos: [3]int{head.X, head.Y, head.Z}, Yaw: yaw, Pitch: pitch}
	previous := sess.respawnPoint()
	sess.setRespawnPoint(point)
	if previous.Dimension != point.Dimension || previous.Pos != point.Pos {
		s.sendSystemChatComponent(sess, component{translate: "block.minecraft.set_spawn"})
	}
	if !s.bedSkyAllowsSleep(d) {
		s.sendActionBar(sess, component{translate: "block.minecraft.bed.no_sleep"})
		s.swingRespawnBlock(sess)
		return
	}
	if s.monstersPreventRest(sess, head) {
		s.sendActionBar(sess, component{translate: "block.minecraft.bed.not_safe"})
		s.swingRespawnBlock(sess)
		return
	}
	sess.sleeping.Store(true)
	sess.sleepTicks.Store(0)
	s.markSleepActive(sess)
	sess.sleepingPos.Store(head)
	sess.setStat(statCustom, int32(CustomStatIDs["time_since_rest"]), 0)
	sess.addCustomStat("sleep_in_bed", 1)
	s.swingRespawnBlock(sess)
	s.publishBedState(sess, head, foot, true)
	s.setBedOccupied(d, head, true)
	s.fireSleptInBed(sess)
	s.announceSleepChange(sess)
	// LivingEntity.startSleeping ends with setPosToBed — the sleeper's
	// entity position snaps to the head half's center raised by
	// 0.6875. Trackers learn it through the normal position sync; the
	// sleeper's own client predicts the same snap, so no SyncPos.
	bx, by, bz := float64(head.X)+0.5, float64(head.Y)+0.6875, float64(head.Z)+0.5
	s.moveForBed(sess, bx, by, bz, yaw, pitch, og)
}

// Both entry and waking use integer sky darkness, including the
// current rain and thunder interpolation, independent of block light.
func (s *Server) bedSkyAllowsSleep(d *dimension) bool {
	return int(15-s.environmentSkyLevel(d)) >= 4
}

// ServerPlayer's nighttime safety check uses the mob's body, not a
// distance from the player's feet. Center the horizontal rectangle on
// the head half, and the vertical interval on the bed's lower face.
func (s *Server) monstersPreventRest(sess *Session, head world.Pos) bool {
	if sess.mode() == GameModeCreative {
		return false
	}
	x, y, z := float64(head.X)+.5, float64(head.Y), float64(head.Z)+.5
	region := aabb{x - 8, y - 5, z - 8, x + 8, y + 5, z + 8}
	dim := sess.dimName()
	s.entities.mu.RLock()
	defer s.entities.mu.RUnlock()
	for _, e := range s.entities.byID {
		if e.Dormant || e.Dim != dim || !preventsPlayerRest(e, sess.uuid) {
			continue
		}
		dims := entityBBDims(e)
		half, height := float64(float32(dims[0])*.5), float64(float32(dims[1]))
		box := aabb{e.X - half, e.Y, e.Z - half, e.X + half, e.Y + height, e.Z + half}
		if region.intersects(box) {
			return true
		}
	}
	return false
}

// A bed threat is distinct from both the hostile spawn category
// and the entity's current attack target. In particular, a calm
// enderman prevents rest while a zombified piglin checks the player.
func preventsPlayerRest(e *Entity, player [16]byte) bool {
	name, _ := EntityTypeName(e.Type)
	switch name {
	case "zombified_piglin":
		return e.AngryAt != ([16]byte{}) && e.AngryAt == player
	case "blaze", "bogged", "breeze", "cave_spider", "creaking",
		"creeper", "drowned", "elder_guardian", "enderman", "endermite",
		"evoker", "giant", "guardian", "husk", "illusioner",
		"parched", "piglin", "piglin_brute", "pillager", "ravager",
		"silverfish", "skeleton", "spider", "stray", "vex",
		"vindicator", "warden", "witch", "wither", "wither_skeleton",
		"zoglin", "zombie", "zombie_villager":
		return true
	}
	return false
}

func withinBedReach(pos world.Pos, x, y, z float64) bool {
	return math.Abs(x-(float64(pos.X)+0.5)) <= 3 &&
		math.Abs(y-float64(pos.Y)) <= 2 && math.Abs(z-(float64(pos.Z)+0.5)) <= 3
}

func respawnFacingYaw(point world.Pos, stand [3]float64) float32 {
	dx, dy, dz := float64(point.X)+0.5-stand[0], float64(point.Y)-stand[1], float64(point.Z)+0.5-stand[2]
	if length := math.Sqrt(float64(dx*dx) + float64(dy*dy) + float64(dz*dz)); length > 0 {
		dx, dz = dx/length, dz/length
	}
	angle := float64(commandFacingRadians(dz, dx) * float64(commandDegreesPerRadian))
	return float32(wrapDeg64(angle - 90))
}

// bedFacingOpposite flips a bed facing across the axis.
func bedFacingOpposite(facing string) string {
	switch facing {
	case "north":
		return "south"
	case "south":
		return "north"
	case "west":
		return "east"
	case "east":
		return "west"
	}
	return facing
}

// setBedOccupied changes the head and its matching foot. The foot
// sees the same occupancy as the head on a complete bed.
func (s *Server) setBedOccupied(d *dimension, head world.Pos, occupied bool) {
	block := d.w.GetBlock(head)
	part, _ := world.StateProperty(block, "part")
	if !isBedBlock(block) || part != "head" {
		return
	}
	value := "false"
	if occupied {
		value = "true"
	}
	s.setBedHalfOccupied(d, head, block, value)
	facing, _ := world.StateProperty(block, "facing")
	foot := bedFacingRel(head, bedFacingOpposite(facing))
	other := d.w.GetBlock(foot)
	name, _ := world.StateOwner(block)
	otherName, _ := world.StateOwner(other)
	otherPart, _ := world.StateProperty(other, "part")
	otherFacing, _ := world.StateProperty(other, "facing")
	if otherName == name && otherPart == "foot" && otherFacing == facing {
		s.setBedHalfOccupied(d, foot, other, value)
	}
}

func (s *Server) setBedHalfOccupied(d *dimension, pos world.Pos, block world.Block, value string) {
	next, ok := world.WithProperty(block, "occupied", value)
	if !ok || next == block {
		return
	}
	d.w.SetBlock(pos, next)
	s.broadcastBlockState(d, pos, next)
}

type wakeReason uint8

const (
	wakeNormal wakeReason = iota // manual wake or daylight
	wakeNightSkip
	wakeInterrupted
)

// stopSleeping wakes one session. Vanilla's LivingEntity.stopSleeping
// first runs the bed lambda — only when the head half is still a bed:
// both halves become free, findStandUpPosition picks a spot,
// and the sleeper's position snaps there with the yaw swung to face
// the bed (xRot zeroed). Then pose returns to standing and
// sleeping_pos clears — the meta broadcast carries both.
func (s *Server) stopSleeping(sess *Session, reason wakeReason) {
	if !sess.sleeping.Load() {
		return
	}
	if sess.ver.Protocol == ProtocolVersion {
		const leaveBed = 2
		s.sendEntityAnimation(nil, sess.entityID.Load(), leaveBed, true)
	}
	sess.sleeping.Store(false)
	// An interruption never leaves a rested player for a cat's gift.
	if reason == wakeInterrupted {
		sess.sleepTicks.Store(0)
	} else {
		sess.sleepTicks.Store(100)
		s.markSleepActive(sess)
	}
	h, _ := sess.sleepingPos.Load().(world.Pos)
	sess.sleepingPos.Store(world.Pos{})
	d := sess.dimension()
	headB := d.w.GetBlock(h)
	foot := h
	if isBedBlock(headB) {
		facing, _ := world.StateProperty(headB, "facing")
		foot = bedFacingRel(h, bedFacingOpposite(facing))
		s.setBedOccupied(d, h, false)
		_, _, _, yaw, _, og := sess.Pos()
		stand, ok := s.findStandUpPosition(d, h, facing, yaw)
		sx, sy, sz := float64(h.X)+0.5, float64(h.Y)+1.1, float64(h.Z)+0.5
		if ok {
			sx, sy, sz = stand[0], stand[1], stand[2]
		}
		// The wake yaw swings the view toward the bed center:
		// wrapDegrees(atan2(dirZ, dirX)*deg - 90) with dir = bedCenter
		// minus stand position normalized.
		dx, dz := float64(h.X)+0.5-sx, float64(h.Z)+0.5-sz
		n := math.Hypot(dx, dz)
		newYaw := yaw
		if n > 0 {
			const degrees = float64(float32(180) / float32(math.Pi))
			newYaw = wrapDegrees32(float32(float64(math.Atan2(dz/n, dx/n)*degrees) - 90))
		}
		s.moveForBed(sess, sx, sy, sz, newYaw, 0, og)
	}
	s.publishBedState(sess, h, foot, false)
	// A changed count precedes the position correction. Entering
	// spectator mode already removed this player from the roster.
	if reason != wakeNightSkip && sess.mode() != GameModeSpectator {
		s.announceSleepChange(sess)
	}
	if sess.ver.Protocol == ProtocolVersion {
		x, y, z, _, _, _ := sess.Pos()
		_ = s.sendSyncPos(sess, x, y, z)
	}
}

// dirStep maps a horizontal facing name to its unit step — vanilla's
// Direction normals (north = -z, south = +z, west = -x, east = +x).
var dirStep = map[string][2]int{
	"north": {0, -1}, "south": {0, 1}, "west": {-1, 0}, "east": {1, 0},
}

// dirClockWise is Direction.getClockWise on the horizontal ring.
var dirClockWise = map[string]string{
	"north": "east", "east": "south", "south": "west", "west": "north",
}

// dirToYRot maps a horizontal direction to vanilla's yaw degrees —
// the angle Direction.get2DDataValue family uses (S=0, W=90, N=180,
// E=270/-90).
func dirToYRot(d string) float64 {
	switch d {
	case "south":
		return 0
	case "west":
		return 90
	case "north":
		return 180
	case "east":
		return -90
	}
	return 0
}

// isFacingAngle mirrors Direction.isFacingAngle: whether the entity's
// look vector (x=-sin yaw, z=cos yaw) points with a positive dot into
// the direction's normal.
func isFacingAngle(dir string, yawDeg float32) bool {
	n := dirStep[dir]
	r := float64(yawDeg * float32(math.Pi/180))
	return float32(-mthSin(r)*float32(n[0]))+float32(mthCos(r)*float32(n[1])) > 0
}

// bedWakeOffsets reproduces BedBlock's bedStandUpOffsets: the ten
// around-the-bed candidates of bedSurroundStandUpOffsets (walked from
// the stand side d around the foot toward the head side f) then the
// two bedAboveStandUpOffsets fallbacks (on the head, on the foot).
// Offsets are (dx,dz) relative to the head half at bed level.
func bedWakeOffsets(f, d [2]int) [][2]int {
	return [][2]int{
		{d[0], d[1]},
		{d[0] - f[0], d[1] - f[1]},
		{d[0] - 2*f[0], d[1] - 2*f[1]},
		{-2 * f[0], -2 * f[1]},
		{-d[0] - 2*f[0], -d[1] - 2*f[1]},
		{-d[0] - f[0], -d[1] - f[1]},
		{-d[0], -d[1]},
		{-d[0] + f[0], -d[1] + f[1]},
		{f[0], f[1]},
		{d[0] + f[0], d[1] + f[1]},
		{0, 0},
		{-f[0], -f[1]},
	}
}

// findStandUpPosition is BedBlock.findStandUpPosition, bunk branch
// included. The stand side starts at the bed's clockwise side and
// flips to its opposite when the sleeper's yaw faces that side; each
// candidate walks DismountHelper.findSafeDismountLocation, first with
// the strict danger checks on, then without. isBunkBed (a bed cell
// directly under the head) swaps the scan order — the vanilla bunk
// pass tries the surround ring at the head and one level down, then
// the above cells, before the loose repeats.
func (s *Server) findStandUpPosition(d *dimension, head world.Pos, facing string, yaw float32) ([3]float64, bool) {
	f := dirStep[facing]
	side := dirClockWise[facing]
	if isFacingAngle(side, yaw) {
		side = bedFacingOpposite(side)
	}
	offs := bedWakeOffsets(f, dirStep[side])
	surround, above := offs[:10], offs[10:]
	scan := func(base world.Pos, cand [][2]int, strict bool) ([3]float64, bool) {
		for _, o := range cand {
			p := world.Pos{X: base.X + o[0], Y: base.Y, Z: base.Z + o[1]}
			if v, ok := s.findSafeDismountLocation(d, p, strict); ok {
				return v, true
			}
		}
		return [3]float64{}, false
	}
	belowHead := world.Pos{X: head.X, Y: head.Y - 1, Z: head.Z}
	if isBedBlock(d.w.GetBlock(belowHead)) {
		// findBunkBedStandUpPosition — surround at head, surround at
		// the bunk below, above at head, all strict; then the loose
		// repeats of the first two, then the loose above.
		if v, ok := scan(head, surround, true); ok {
			return v, true
		}
		if v, ok := scan(belowHead, surround, true); ok {
			return v, true
		}
		if v, ok := scan(head, above, true); ok {
			return v, true
		}
		if v, ok := scan(head, surround, false); ok {
			return v, true
		}
		if v, ok := scan(belowHead, surround, false); ok {
			return v, true
		}
		return scan(head, above, false)
	}
	for _, strict := range []bool{true, false} {
		for _, o := range offs {
			p := world.Pos{X: head.X + o[0], Y: head.Y, Z: head.Z + o[1]}
			if v, ok := s.findSafeDismountLocation(d, p, strict); ok {
				return v, true
			}
		}
	}
	return [3]float64{}, false
}

// noCollisionBlocks approximates the empty-collision set beyond the
// fluid-flow "non solid" decorations: attachables and plates that have
// no collision shape in vanilla.
var noCollisionBlocks = map[string]bool{
	"oak_sign": true, "spruce_sign": true, "birch_sign": true, "jungle_sign": true,
	"acacia_sign": true, "dark_oak_sign": true, "mangrove_sign": true,
	"cherry_sign": true, "pale_oak_sign": true, "bamboo_sign": true,
	"crimson_sign": true, "warped_sign": true, "oak_wall_sign": true,
	"spruce_wall_sign": true, "birch_wall_sign": true, "jungle_wall_sign": true,
	"acacia_wall_sign": true, "dark_oak_wall_sign": true, "mangrove_wall_sign": true,
	"cherry_wall_sign": true, "pale_oak_wall_sign": true, "bamboo_wall_sign": true,
	"crimson_wall_sign": true, "warped_wall_sign": true,
	"oak_hanging_sign": true, "spruce_hanging_sign": true, "birch_hanging_sign": true,
	"jungle_hanging_sign": true, "acacia_hanging_sign": true,
	"dark_oak_hanging_sign": true, "mangrove_hanging_sign": true,
	"cherry_hanging_sign": true, "pale_oak_hanging_sign": true,
	"bamboo_hanging_sign": true, "crimson_hanging_sign": true,
	"warped_hanging_sign":   true,
	"oak_wall_hanging_sign": true, "spruce_wall_hanging_sign": true,
	"birch_wall_hanging_sign": true, "jungle_wall_hanging_sign": true,
	"acacia_wall_hanging_sign": true, "dark_oak_wall_hanging_sign": true,
	"mangrove_wall_hanging_sign": true, "cherry_wall_hanging_sign": true,
	"pale_oak_wall_hanging_sign": true, "bamboo_wall_hanging_sign": true,
	"crimson_wall_hanging_sign": true, "warped_wall_hanging_sign": true,
	"white_banner": true, "orange_banner": true, "magenta_banner": true,
	"light_blue_banner": true, "yellow_banner": true, "lime_banner": true,
	"pink_banner": true, "gray_banner": true, "light_gray_banner": true,
	"cyan_banner": true, "purple_banner": true, "blue_banner": true,
	"brown_banner": true, "green_banner": true, "red_banner": true,
	"black_banner": true, "white_wall_banner": true, "orange_wall_banner": true,
	"magenta_wall_banner": true, "light_blue_wall_banner": true,
	"yellow_wall_banner": true, "lime_wall_banner": true, "pink_wall_banner": true,
	"gray_wall_banner": true, "light_gray_wall_banner": true,
	"cyan_wall_banner": true, "purple_wall_banner": true, "blue_wall_banner": true,
	"brown_wall_banner": true, "green_wall_banner": true, "red_wall_banner": true,
	"black_wall_banner": true,
	"stone_button":      true, "oak_button": true, "spruce_button": true,
	"birch_button": true, "jungle_button": true, "acacia_button": true,
	"dark_oak_button": true, "mangrove_button": true, "cherry_button": true,
	"pale_oak_button": true, "bamboo_button": true, "crimson_button": true,
	"warped_button": true, "polished_blackstone_button": true,
	"stone_pressure_plate": true, "oak_pressure_plate": true,
	"spruce_pressure_plate": true, "birch_pressure_plate": true,
	"jungle_pressure_plate": true, "acacia_pressure_plate": true,
	"dark_oak_pressure_plate": true, "mangrove_pressure_plate": true,
	"cherry_pressure_plate": true, "pale_oak_pressure_plate": true,
	"bamboo_pressure_plate": true, "crimson_pressure_plate": true,
	"warped_pressure_plate": true, "polished_blackstone_pressure_plate": true,
	"light_weighted_pressure_plate": true, "heavy_weighted_pressure_plate": true,
	"ladder": true, "end_rod": true, "lightning_rod": true,
	"flower_pot": true, "potted_oak_sapling": true, "potted_spruce_sapling": true,
	"potted_birch_sapling": true, "potted_jungle_sapling": true,
	"potted_acacia_sapling": true, "potted_dark_oak_sapling": true,
	"potted_mangrove_propagule": true, "potted_cherry_sapling": true,
	"potted_pale_oak_sapling": true, "potted_bamboo": true,
	"potted_crimson_fungus": true, "potted_warped_fungus": true,
	"potted_crimson_roots": true, "potted_warped_roots": true,
	"potted_red_mushroom": true, "potted_brown_mushroom": true,
	"potted_fern": true, "potted_dead_bush": true, "potted_cactus": true,
	"potted_dandelion": true, "potted_poppy": true, "potted_blue_orchid": true,
	"potted_allium": true, "potted_azure_bluet": true, "potted_red_tulip": true,
	"potted_orange_tulip": true, "potted_white_tulip": true,
	"potted_pink_tulip": true, "potted_oxeye_daisy": true,
	"potted_cornflower": true, "potted_lily_of_the_valley": true,
	"potted_wither_rose": true, "potted_torchflower": true,
	"potted_open_eyeblossom": true, "potted_closed_eyeblossom": true,
	"pale_hanging_moss": true, "torchflower_crop": true,
	"candle": true, "white_candle": true, "orange_candle": true,
	"magenta_candle": true, "light_blue_candle": true, "yellow_candle": true,
	"lime_candle": true, "pink_candle": true, "gray_candle": true,
	"light_gray_candle": true, "cyan_candle": true, "purple_candle": true,
	"blue_candle": true, "brown_candle": true, "green_candle": true,
	"red_candle": true, "black_candle": true,
	"candle_cake": true, "white_candle_cake": true, "orange_candle_cake": true,
	"magenta_candle_cake": true, "light_blue_candle_cake": true,
	"yellow_candle_cake": true, "lime_candle_cake": true,
	"pink_candle_cake": true, "gray_candle_cake": true,
	"light_gray_candle_cake": true, "cyan_candle_cake": true,
	"purple_candle_cake": true, "blue_candle_cake": true,
	"brown_candle_cake": true, "green_candle_cake": true,
	"red_candle_cake": true, "black_candle_cake": true,
	"conduit": true, "structure_void": true, "pointed_dripstone": false,
	"redstone_wall_torch": true, "soul_wall_torch": true, "wall_torch": true,
	"amethyst_cluster": true, "small_amethyst_bud": true,
	"medium_amethyst_bud": true, "large_amethyst_bud": true,
	"sculk_sensor": false, "calibrated_sculk_sensor": false,
	"sculk_shrieker": false, "turtle_egg": false, "frogspawn": true,
	"sea_pickle": false, "sniffer_egg": false,
}

// collisionInterval approximates a block collision shape as a single
// vertical interval inside its cell — [minY, maxY] in block fractions.
// ok=false means an empty collision shape (vanilla's
// VoxelShape.isEmpty). This models the shapes the stand-up search and
// the bounding-box check actually meet; complex multi-part shapes
// (stairs, hoppers, cauldrons) are approximated by their outer
// vertical extent. Floor searches use the measured tops of panes and bars.
func collisionInterval(b world.Block, forFloor bool) ([2]float64, bool) {
	if world.NonSolid(b) {
		return [2]float64{}, false
	}
	name, ok := world.StateOwner(b)
	if !ok {
		return [2]float64{}, false
	}
	if noCollisionBlocks[name] {
		return [2]float64{}, false
	}
	if strings.HasSuffix(name, "_slab") {
		if t, _ := world.StateProperty(b, "type"); t == "top" {
			return [2]float64{0.5, 1.0}, true
		} else if t == "double" {
			return [2]float64{0, 1.0}, true
		}
		return [2]float64{0, 0.5}, true
	}
	if strings.HasSuffix(name, "_carpet") {
		return [2]float64{0, 1.0 / 16}, true
	}
	if name == "snow" {
		if l, _ := world.StateProperty(b, "layers"); l != "" {
			var n int
			for _, c := range l {
				n = n*10 + int(c-'0')
			}
			if n > 0 {
				return [2]float64{0, float64(n) / 8}, true
			}
		}
		return [2]float64{0, 1.0 / 8}, true
	}
	switch name {
	case "farmland", "dirt_path", "honey_block", "cactus":
		return [2]float64{0, 15.0 / 16}, true
	case "soul_sand", "mud":
		return [2]float64{0, 14.0 / 16}, true
	case "chest", "trapped_chest", "ender_chest":
		return [2]float64{0, 14.0 / 16}, true
	case "enchanting_table":
		return [2]float64{0, 12.0 / 16}, true
	case "end_portal_frame":
		return [2]float64{0, 13.0 / 16}, true
	case "daylight_detector":
		return [2]float64{0, 6.0 / 16}, true
	case "lily_pad":
		return [2]float64{0, 1.5 / 16}, true
	case "bed":
	}
	if isBedBlock(b) {
		return [2]float64{0, 9.0 / 16}, true
	}
	if strings.HasSuffix(name, "_fence") || strings.HasSuffix(name, "_wall") ||
		strings.HasSuffix(name, "_fence_gate") {
		return [2]float64{0, 1.5}, true
	}
	if strings.HasSuffix(name, "_pane") || name == "iron_bars" {
		if !forFloor {
			return [2]float64{0, 1.5}, true
		}
		boxes := vanillaShapes[stateShapeRow(b).collision]
		if len(boxes) == 0 {
			return [2]float64{}, false
		}
		top := boxes[0][4]
		for _, box := range boxes[1:] {
			top = max(top, box[4])
		}
		return [2]float64{0, top}, true
	}
	if strings.HasSuffix(name, "_trapdoor") {
		if o, _ := world.StateProperty(b, "open"); o == "true" {
			return [2]float64{}, false
		}
		return [2]float64{0, 3.0 / 16}, true
	}
	return [2]float64{0, 1.0}, true
}

// burningBlock mirrors NodeEvaluator.isBurningBlock: the FIRE tag
// (fire, soul_fire), lava, magma_block, a lit campfire, or a lava
// cauldron.
func burningBlock(b world.Block) bool {
	name, _ := world.StateOwner(b)
	switch name {
	case "fire", "soul_fire", "lava", "magma_block", "lava_cauldron":
		return true
	case "campfire", "soul_campfire":
		lit, _ := world.StateProperty(b, "lit")
		return lit == "true"
	}
	return false
}

// playerBlockDangerous mirrors EntityType.isBlockDangerous for the
// player type: burning blocks plus wither_rose, sweet_berry_bush,
// cactus and powder_snow (the player has no block immunity and is not
// fire-immune).
func playerBlockDangerous(b world.Block) bool {
	if burningBlock(b) {
		return true
	}
	name, _ := world.StateOwner(b)
	switch name {
	case "wither_rose", "sweet_berry_bush", "cactus", "powder_snow":
		return true
	}
	return false
}

// invalidSpawnInside is the minecraft:invalid_spawn_inside block tag —
// a player can never stand up inside end_portal or end_gateway.
func invalidSpawnInside(b world.Block) bool {
	name, _ := world.StateOwner(b)
	return name == "end_portal" || name == "end_gateway"
}

// findSafeDismountLocation mirrors
// DismountHelper.findSafeDismountLocation for the player type at a
// single candidate cell at bed level. strict carries vanilla's
// requireSafe flag: dangerous-cell and dangerous-floor checks run only
// on the first (strict) pass. The floor height comes from the
// collision top in the candidate cell — or, when that is empty, the
// cell below's top pushed up one (getBlockFloorHeight's two-level
// supplier). A floor at exactly 1.0 or absent fails, then the player
// bounding box (0.6 x 1.8) must clear every block collision shape it
// overlaps, and neither the cell nor the one above may be
// invalid_spawn_inside.
func (s *Server) findSafeDismountLocation(d *dimension, p world.Pos, strict bool) ([3]float64, bool) {
	st := d.w.GetBlock(p)
	if strict && playerBlockDangerous(st) {
		return [3]float64{}, false
	}
	below := posAbove(p, -1)
	interval, ok := collisionInterval(st, true)
	floor := interval[1]
	if !ok {
		interval, ok = collisionInterval(d.w.GetBlock(below), true)
		floor = interval[1] - 1
	}
	if !ok || floor < 0 || floor >= 1.0 {
		return [3]float64{}, false
	}
	if strict && floor <= 0 && playerBlockDangerous(d.w.GetBlock(below)) {
		return [3]float64{}, false
	}
	// standPos = Vec3.upFromBottomCenterOf(p, floor): the cell's
	// bottom center lifted by the floor fraction.
	sx, sy, sz := float64(p.X)+0.5, float64(p.Y)+floor, float64(p.Z)+0.5
	// The player's standing bounding box at standPos — 0.6 wide, 1.8
	// tall — must overlap no block collision shape.
	minX, maxX := sx-0.3, sx+0.3
	minY, maxY := sy, sy+1.8
	minZ, maxZ := sz-0.3, sz+0.3
	for bx := int(math.Floor(minX)); bx <= int(math.Floor(maxX)); bx++ {
		for by := int(math.Floor(minY)); by <= int(math.Floor(maxY)); by++ {
			for bz := int(math.Floor(minZ)); bz <= int(math.Floor(maxZ)); bz++ {
				iv, ok := collisionInterval(d.w.GetBlock(world.Pos{X: bx, Y: by, Z: bz}), false)
				if !ok {
					continue
				}
				cMin, cMax := float64(by)+iv[0], float64(by)+iv[1]
				if cMin < maxY && cMax > minY {
					return [3]float64{}, false
				}
			}
		}
	}
	if invalidSpawnInside(st) || invalidSpawnInside(d.w.GetBlock(world.Pos{X: p.X, Y: p.Y + 1, Z: p.Z})) {
		return [3]float64{}, false
	}
	return [3]float64{sx, sy, sz}, true
}

// A sleeping position shares the next tracker update with pose and
// other dirty player fields. The two halves may be in separate columns.
type bedUpdate struct {
	dim        *dimension
	head, foot world.Pos
	asleep     bool
}

func (u bedUpdate) writePosition(b *protocol.Buffer) {
	b.Byte(metaSleepingPosIndex)
	b.Byte(metaSleepingPosType)
	b.Bool(u.asleep)
	if u.asleep {
		b.Long(int64(protocol.EncodePosition(int32(u.head.X), int32(u.head.Y), int32(u.head.Z))))
	}
}

func (s *Server) publishBedState(sess *Session, head, foot world.Pos, asleep bool) {
	eid := sess.entityID.Load()
	if eid == 0 {
		return
	}
	u := bedUpdate{sess.dimension(), head, foot, asleep}
	pose := int32(poseStanding)
	if asleep {
		pose = poseSleeping
	}
	if sess.ver.Protocol == ProtocolVersion {
		s.setPlayerPose(sess, pose)
		sess.pendingBed = &u
		return
	}
	dim := sess.dimName()
	var b protocol.Buffer
	b.VarInt(eid)
	b.Byte(metaPoseIndex)
	b.Byte(metaPoseType)
	b.VarInt(pose)
	u.writePosition(&b)
	b.Byte(0xFF)
	body := b.Bytes()
	cache := javaEntityBodyCache{}
	s.sessions.Range(func(_, v any) bool {
		other := v.(*Session)
		if other.state.Load() != StatePlay || !other.spawned.Load() || other.dimName() != dim {
			return true
		}
		_ = cache.writeMetadata(other, mustEntityType("player"), body)
		return true
	})
}

// A bed snap uses the regular movement tracker. Only the waking
// client also gets a position correction.
func (s *Server) moveForBed(sess *Session, x, y, z float64, yaw, pitch float32, ground bool) {
	sess.setPos(x, y, z, yaw, pitch, ground)
	eid := sess.entityID.Load()
	if eid == 0 {
		return
	}
	if sess.ver.Protocol == ProtocolVersion && s.entities.trackCommandTeleport(sess, sess.position()) {
		sess.supportMotionPending = supportMotionNone
		if s.entities.claimPlayerTravelMotion(eid, ground) {
			sess.supportMotionPending = supportMotionOnDescent
		}
		s.publishPlayerMovedOwned(&sess.playerRecord)
		return
	}
	s.entities.Update(eid, x, y, z, yaw, pitch, ground)
	s.broadcastEntityTeleport(sess, eid, x, y, z, yaw, pitch, ground)
}

func (sess *Session) sleepingPositionNBT() []int32 {
	if sess.sleeping.Load() {
		if head, ok := sess.sleepingPos.Load().(world.Pos); ok {
			return []int32{int32(head.X), int32(head.Y), int32(head.Z)}
		}
	}
	return nil
}

func (s *Server) advancePlayerSleepTimers() bool {
	m := s.sessions.snapshot()
	entSeq := s.entities.nextID.Load()
	if m != s.flushHot.sleepMembers {
		s.flushHot.sleepMembers = m
		s.flushHot.sleepEntitySeq = entSeq
		if m != nil {
			for _, entry := range m.entries {
				sess := entry.player
				if sess.sleeping.Load() || sess.sleepTicks.Load() > 0 {
					s.markSleepActive(sess)
				}
			}
		}
	} else if prevSeq := s.flushHot.sleepEntitySeq; entSeq != prevSeq {
		s.flushHot.sleepEntitySeq = entSeq
		if prevSeq < 1 {
			prevSeq = 1
		}
		for id := prevSeq; id < entSeq; id++ {
			if ep, ok := s.entities.GetPtr(id); ok && ep.javaPlayer != nil {
				sess := ep.javaPlayer
				if sess.sleeping.Load() || sess.sleepTicks.Load() > 0 {
					s.markSleepActive(sess)
				}
			}
		}
	}
	if len(s.flushHot.sleepActive) == 0 {
		return false
	}
	hasRested := false
	for sess := range s.flushHot.sleepActive {
		if cur, ok := s.sessions.Load(sess.id); !ok || cur != sess {
			delete(s.flushHot.sleepActive, sess)
			continue
		}
		if !sess.gameplayTickReady() || !sess.spawned.Load() {
			if !sess.sleeping.Load() && sess.sleepTicks.Load() == 0 {
				delete(s.flushHot.sleepActive, sess)
			}
			continue
		}
		if sess.sleeping.Load() {
			head, _ := sess.sleepingPos.Load().(world.Pos)
			if sess.mode() == GameModeSpectator || !isBedBlock(sess.dimension().w.GetBlock(head)) {
				s.stopSleeping(sess, wakeInterrupted)
			} else if !s.bedSkyAllowsSleep(sess.dimension()) {
				// Daylight wakes an individual even when the roster cannot
				// skip the night. This check also runs on frozen player frames.
				s.stopSleeping(sess, wakeNormal)
			} else if sess.sleepTicks.Load() < 100 {
				// Player.tick: sleepCounter++ capped at 100 while asleep.
				sess.sleepTicks.Add(1)
			}
		} else if t := sess.sleepTicks.Load(); t > 0 {
			// ...and >0 while awake it counts to 110, then zeroes.
			if t+1 >= 110 {
				sess.sleepTicks.Store(0)
			} else {
				sess.sleepTicks.Add(1)
			}
		}
		if sess.sleeping.Load() {
			if sess.mode() != GameModeSpectator && sess.sleepTicks.Load() >= 100 {
				hasRested = true
			}
		} else if sess.sleepTicks.Load() == 0 {
			delete(s.flushHot.sleepActive, sess)
		}
	}
	return hasRested
}

type sleepCount struct{ eligible, sleeping, rested int64 }

func (c sleepCount) required(percentage int64) int64 {
	return max(1, (c.eligible*percentage+99)/100)
}

// Spectators hear the level's progress messages but do not contribute
// to any of the three counts. Only rested sleepers can advance the clock.
func (s *Server) countSleepers(counts map[string]sleepCount) {
	s.sessions.Range(func(_, v any) bool {
		p := v.(*Session)
		if !p.gameplayTickReady() || p.mode() == GameModeSpectator {
			return true
		}
		dim := p.dimName()
		c := counts[dim]
		c.eligible++
		if p.sleeping.Load() {
			c.sleeping++
			if p.sleepTicks.Load() >= 100 {
				c.rested++
			}
		}
		counts[dim] = c
		return true
	})
}

// Announce transitions when a player enters or leaves a bed. A high
// percentage disables the public count and warns only the new sleeper.
func (s *Server) announceSleepChange(player *Session) {
	percentage := int64(s.gameRuleInt("minecraft:players_sleeping_percentage"))
	if percentage > 100 {
		if player.sleeping.Load() && player.mode() != GameModeSpectator {
			s.sendActionBar(player, translatable("sleep.not_possible"))
		}
		return
	}
	dim := player.dimName()
	counts := make(map[string]sleepCount)
	s.countSleepers(counts)
	count := counts[dim]
	required := count.required(percentage)
	message := translatable("sleep.skipping_night")
	if count.sleeping < required {
		message = translatable("sleep.players_sleeping", int32(count.sleeping), int32(required))
	}
	s.sessions.Range(func(_, v any) bool {
		p := v.(*Session)
		if p.gameplayTickReady() && p.dimName() == dim {
			s.sendActionBar(p, message)
		}
		return true
	})
}

// Player frames can complete a night while the world is frozen.
// On a running world, evaluate after the normal weather update.
func (s *Server) sleepTickStep() {
	if !s.advancePlayerSleepTimers() {
		return
	}
	percentage := int64(s.gameRuleInt("minecraft:players_sleeping_percentage"))
	counts := make(map[string]sleepCount)
	s.countSleepers(counts)
	for dim, count := range counts {
		if count.rested < count.required(percentage) {
			continue
		}
		if s.gameRuleBool("minecraft:advance_time") {
			s.setDayTime((s.dayTime()/24000 + 1) * 24000)
		}
		if dim == dimOverworld && s.gameRuleBool("minecraft:advance_weather") && s.isRaining() {
			// Clear both phases while keeping the clear-weather countdown
			// if the rain is still fading from a recent change.
			s.setWeatherDurationOwned(s.weatherTimers.clear, false, false)
		}
		s.sessions.Range(func(_, v any) bool {
			p := v.(*Session)
			if p.gameplayTickReady() && p.dimName() == dim {
				s.stopSleeping(p, wakeNightSkip)
			}
			return true
		})
	}
}
