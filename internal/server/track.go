package server

import (
	"math"
)

// track.go — per-player entity pairing, mc-go's equivalent of vanilla's
// ChunkMap.TrackedEntity.
//
// A player is paired with an entity while all of (updatePlayer):
//   - squared distance <= (min(playerViewDistance, effectiveRange))²
//     in blocks — Euclidean, not axis-aligned; each range measured in
//     chunks is multiplied by 16
//   - entity.broadcastToPlayer(player) — true for everything mc-go
//     models except the pairing player itself
//   - isChunkTracked(player, entityChunk): the column is inside the
//     player's tracking view AND its chunk packet has actually gone
//     out (mc-go: sess.sent holds delivered columns; queued alone is
//     still streaming, which is why a just-tp'd entity can unpair)
//
// effectiveRange widens the entity's clientTrackingRange*16 to the
// largest indirect passenger's (getEffectiveRange), scaled by
// entity-broadcast-range-percentage — default 100, i.e. unchanged.
//
// Pairing sends the spawn bundle (add_entity + pairing data —
// ClientboundBundlePacket wrapping is its own gap); unpairing sends
// remove_entities. Vanilla evaluates on section moves: an entity's
// 16-block section changed, a player's section changed (every entity
// vs that player), a player moved anywhere (entity map vs player,
// from updatePlayerPos), an entity was added, or tracking stopped.
//
// trackSpec is {clientTrackingRange chunks, updateInterval ticks}
// per entity type, extracted from the 26.2 jar — see
// tools/trackprobe (trackranges.txt). The interval gates vanilla's
// ServerEntity.sendChanges cadence; mc-go still syncs every tick.
var trackSpec = map[string][2]int{
	"acacia_boat":            {10, 3},
	"acacia_chest_boat":      {10, 3},
	"allay":                  {8, 2},
	"area_effect_cloud":      {10, 2147483647},
	"armadillo":              {10, 3},
	"armor_stand":            {10, 3},
	"arrow":                  {4, 20},
	"axolotl":                {10, 3},
	"bamboo_chest_raft":      {10, 3},
	"bamboo_raft":            {10, 3},
	"bat":                    {5, 3},
	"bee":                    {8, 3},
	"birch_boat":             {10, 3},
	"birch_chest_boat":       {10, 3},
	"blaze":                  {8, 3},
	"block_display":          {10, 1},
	"bogged":                 {8, 3},
	"breeze":                 {10, 3},
	"breeze_wind_charge":     {4, 10},
	"camel":                  {10, 3},
	"camel_husk":             {10, 3},
	"cat":                    {8, 3},
	"cave_spider":            {8, 3},
	"cherry_boat":            {10, 3},
	"cherry_chest_boat":      {10, 3},
	"chest_minecart":         {8, 3},
	"chicken":                {10, 3},
	"cod":                    {4, 3},
	"copper_golem":           {10, 3},
	"command_block_minecart": {8, 3},
	"cow":                    {10, 3},
	"creaking":               {8, 3},
	"creeper":                {8, 3},
	"dark_oak_boat":          {10, 3},
	"dark_oak_chest_boat":    {10, 3},
	"dolphin":                {5, 3},
	"donkey":                 {10, 3},
	"dragon_fireball":        {4, 10},
	"drowned":                {8, 3},
	"egg":                    {4, 10},
	"elder_guardian":         {10, 3},
	"enderman":               {8, 3},
	"endermite":              {8, 3},
	"ender_dragon":           {10, 3},
	"ender_pearl":            {4, 10},
	"end_crystal":            {16, 2147483647},
	"evoker":                 {8, 3},
	"evoker_fangs":           {6, 2},
	"experience_bottle":      {4, 10},
	"experience_orb":         {6, 20},
	"eye_of_ender":           {4, 4},
	"falling_block":          {10, 20},
	"fireball":               {4, 10},
	"firework_rocket":        {4, 10},
	"fox":                    {8, 3},
	"frog":                   {10, 3},
	"furnace_minecart":       {8, 3},
	"ghast":                  {10, 3},
	"happy_ghast":            {10, 3},
	"giant":                  {10, 3},
	"glow_item_frame":        {10, 2147483647},
	"glow_squid":             {10, 3},
	"goat":                   {10, 3},
	"guardian":               {8, 3},
	"hoglin":                 {8, 3},
	"hopper_minecart":        {8, 3},
	"horse":                  {10, 3},
	"husk":                   {8, 3},
	"illusioner":             {8, 3},
	"interaction":            {10, 3},
	"iron_golem":             {10, 3},
	"item":                   {6, 20},
	"item_display":           {10, 1},
	"item_frame":             {10, 2147483647},
	"jungle_boat":            {10, 3},
	"jungle_chest_boat":      {10, 3},
	"leash_knot":             {10, 2147483647},
	"lightning_bolt":         {16, 2147483647},
	"llama":                  {10, 3},
	"llama_spit":             {4, 10},
	"magma_cube":             {8, 3},
	"mangrove_boat":          {10, 3},
	"mangrove_chest_boat":    {10, 3},
	"mannequin":              {32, 2},
	"marker":                 {0, 3},
	"minecart":               {8, 3},
	"mooshroom":              {10, 3},
	"mule":                   {8, 3},
	"nautilus":               {10, 3},
	"oak_boat":               {10, 3},
	"oak_chest_boat":         {10, 3},
	"ocelot":                 {10, 3},
	"ominous_item_spawner":   {8, 3},
	"painting":               {10, 2147483647},
	"pale_oak_boat":          {10, 3},
	"pale_oak_chest_boat":    {10, 3},
	"panda":                  {10, 3},
	"parched":                {8, 3},
	"parrot":                 {8, 3},
	"phantom":                {8, 3},
	"pig":                    {10, 3},
	"piglin":                 {8, 3},
	"piglin_brute":           {8, 3},
	"pillager":               {8, 3},
	"polar_bear":             {10, 3},
	"splash_potion":          {4, 10},
	"lingering_potion":       {4, 10},
	"pufferfish":             {4, 3},
	"rabbit":                 {8, 3},
	"ravager":                {10, 3},
	"salmon":                 {4, 3},
	"sheep":                  {10, 3},
	"shulker":                {10, 3},
	"shulker_bullet":         {8, 3},
	"silverfish":             {8, 3},
	"skeleton":               {8, 3},
	"skeleton_horse":         {10, 3},
	"slime":                  {10, 3},
	"small_fireball":         {4, 10},
	"sniffer":                {10, 3},
	"snowball":               {4, 10},
	"snow_golem":             {8, 3},
	"spawner_minecart":       {8, 3},
	"spectral_arrow":         {4, 20},
	"spider":                 {8, 3},
	"spruce_boat":            {10, 3},
	"spruce_chest_boat":      {10, 3},
	"squid":                  {8, 3},
	"stray":                  {8, 3},
	"strider":                {10, 3},
	"sulfur_cube":            {10, 3},
	"tadpole":                {10, 3},
	"text_display":           {10, 1},
	"tnt":                    {10, 10},
	"tnt_minecart":           {8, 3},
	"trader_llama":           {10, 3},
	"trident":                {4, 20},
	"tropical_fish":          {4, 3},
	"turtle":                 {10, 3},
	"vex":                    {8, 3},
	"villager":               {10, 3},
	"vindicator":             {8, 3},
	"wandering_trader":       {10, 3},
	"warden":                 {16, 3},
	"wind_charge":            {4, 10},
	"witch":                  {8, 3},
	"wither":                 {10, 3},
	"wither_skeleton":        {8, 3},
	"wither_skull":           {4, 10},
	"wolf":                   {10, 3},
	"zoglin":                 {8, 3},
	"zombie":                 {8, 3},
	"zombie_horse":           {10, 3},
	"zombie_nautilus":        {10, 3},
	"zombie_villager":        {8, 3},
	"zombified_piglin":       {8, 3},
	"player":                 {32, 2},
	"fishing_bobber":         {4, 5},
}

// sectOf maps a position to its 16³ section grid cell — the unit
// vanilla's TrackedEntity.lastSectionPos compares.
func sectOf(x, y, z float64) [3]int {
	return [3]int{
		int(math.Floor(x / 16)),
		int(math.Floor(y / 16)),
		int(math.Floor(z / 16)),
	}
}

// trackRangeBlocks returns the entity's effective tracking span in
// blocks: clientTrackingRange*16 widened across indirect passengers
// (ChunkMap.TrackedEntity.getEffectiveRange). Unknown types fall back
// to the builder default of 10 chunks.
func (s *Server) trackRangeBlocks(e *Entity) float64 {
	name, _ := EntityTypeName(e.Type)
	r := 160.0 // EntityType.Builder default: clientTrackingRange(10)
	if spec, ok := trackSpec[name]; ok {
		r = float64(spec[0] * 16)
	}
	if len(e.Passengers) == 0 {
		return r
	}
	seen := map[int32]bool{e.ID: true}
	stack := append([]int32(nil), e.Passengers...)
	for len(stack) > 0 {
		id := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if seen[id] {
			continue
		}
		seen[id] = true
		pe, ok := s.entities.Get(id)
		if !ok {
			continue
		}
		if pn, ok := EntityTypeName(pe.Type); ok {
			if spec, ok := trackSpec[pn]; ok && float64(spec[0]*16) > r {
				r = float64(spec[0] * 16)
			}
		}
		stack = append(stack, pe.Passengers...)
	}
	return r
}

// trackDeltaTypes is EntityType.trackDeltas' exclusion list — the
// bytecode compares the type against each entry and returns FALSE on a
// match, so these ten types' ServerEntity skips the drift emit unless
// needsSync is flagged (their deltas ride other channels: players move
// themselves, frames/crystals are static). Every other type — hurting
// projectiles included — runs the drift check on every gate-open.
var trackDeltaTypes = map[string]bool{
	"player": true, "llama_spit": true, "wither": true, "bat": true,
	"item_frame": true, "glow_item_frame": true, "leash_knot": true,
	"painting": true, "end_crystal": true, "evoker_fangs": true,
}

// entitySyncInterval is trackSpec's second column — vanilla's
// ServerEntity.updateInterval, the sendChanges cadence per entity
// type. Displays tick every tick, mobs every 3, projectiles every 10,
// items/falling blocks/orbs/arrows every 20, and item frames, glow
// item frames, end crystals, and area effect clouds use MAX_INT so
// their move block never runs off the cadence (position still goes
// out through needsSync/isDirty).
func (s *Server) entitySyncInterval(e *Entity) int64 {
	name, _ := EntityTypeName(e.Type)
	if spec, ok := trackSpec[name]; ok {
		return int64(spec[1])
	}
	return 3
}

// Use the same view cap for entity pairing and chunk delivery. A 776
// player who omitted Client Information starts at the two-column minimum.
func (sess *Session) viewBlocks() float64 {
	return float64(sess.viewRadius(sess.server.currentViewDistance()) * 16)
}

// A column is visible only in the current window and after its chunk
// packet has gone out. A pending or stale column cannot reveal an entity.
func (sess *Session) chunkSeen(cx, cz int) bool {
	x, _, z, _, _, _ := sess.Pos()
	pcx, pcz := chunkCenterAt(x, z)
	dist := sess.viewRadius(sess.server.currentViewDistance())
	return sess.columnSeenFrom(pcx, pcz, dist, cx, cz)
}

func (sess *Session) columnSeenFrom(pcx, pcz, dist, cx, cz int) bool {
	if !chunkInTrackingView(pcx, pcz, dist, cx, cz) {
		return false
	}
	return sess.deliveredFast([2]int{cx, cz})
}

func chunkInTrackingView(pcx, pcz, dist, cx, cz int) bool {
	return chunkInWindow(dist, cx-pcx, cz-pcz)
}

// tracksEntity reports whether the session's seenBy set holds id.
func (sess *Session) tracksEntity(id int32) bool {
	sess.trackMu.Lock()
	defer sess.trackMu.Unlock()
	_, ok := sess.trackedEnts[id]
	return ok
}

// Removing a pairing retires the associated boss bar before the body.
// The entity itself may already be gone. Enqueue outside trackMu.
func (sess *Session) setTracked(id int32, on bool) {
	sess.trackMu.Lock()
	if sess.directory != nil {
		sess.directory.observe(sess, id, on)
	}
	if on {
		if sess.trackedEnts == nil {
			sess.trackedEnts = make(map[int32]struct{})
		}
		sess.trackedEnts[id] = struct{}{}
		sess.trackMu.Unlock()
		return
	}
	delete(sess.trackedEnts, id)
	bar, drop := sess.trackedBars[id]
	delete(sess.trackedBars, id)
	sess.trackMu.Unlock()
	if drop {
		_ = sess.write(sess.ids().PlayBossEvent, bossbarEvent(bar, 1, nil))
	}
}

// trackedPairs reports the session's paired ids — for the remove pass
// that untracks everything (dimension change, disconnect).
func (sess *Session) trackedPairs() []int32 {
	sess.trackMu.Lock()
	defer sess.trackMu.Unlock()
	ids := make([]int32, 0, len(sess.trackedEnts))
	for id := range sess.trackedEnts {
		ids = append(ids, id)
	}
	return ids
}

func trackingEligible(sess *Session, e *Entity) bool {
	if sess.state.Load() != StatePlay || sess.deathTrackingRetired {
		return false
	}
	// A restored late corpse can still be seen until its first admitted
	// death tick, but it does not start tracking entities as a viewer.
	if sess.dead && sess.deathTicks >= playerDeathTrackingAge {
		return false
	}
	if sess.entityID.Load() == e.ID {
		return false // updatePlayer early-outs on player == entity
	}
	// A dormant entity is parked in an unticketed chunk — vanilla
	// keeps it out of the tracker until its chunk loads. A dying mob
	// remains trackable until removal, including for new observers.
	if e.Dormant || e.Dim != sess.dimName() || e.javaPlayer != nil && e.javaPlayer.deathTrackingRetired {
		return false
	}
	return true
}

// A paired living entity keeps its viewers between section changes.
// Leaving the radius within a section does not cut off movement.
func (s *Server) canSendTrackedMove(sess *Session, e *Entity) bool {
	if e.Type == EntityTypePlayer || s.isPlayerEntity(e.ID) {
		return true
	}
	if e.Living && e.lastSect == sectOf(e.X, e.Y, e.Z) {
		return trackingEligible(sess, e)
	}
	return s.pairable(sess, e)
}

func (s *Server) pairable(sess *Session, e *Entity) bool {
	return s.pairableAt(sess, e, e.X, e.Z)
}

func (s *Server) pairableAt(sess *Session, e *Entity, x, z float64) bool {
	if !trackingEligible(sess, e) {
		return false
	}
	px, _, pz, _, _, _ := sess.Pos()
	dx, dz := x-px, z-pz
	span := sess.viewBlocks()
	if tr := s.trackRangeBlocks(e); tr < span {
		span = tr
	}
	if float64(dx*dx)+float64(dz*dz) > span*span {
		return false
	}
	return sess.chunkSeen(int(math.Floor(x/16)), int(math.Floor(z/16)))
}

// pairEnt pairs the session with the entity: the spawn packet plus
// the pairing data vanilla's sendPairingData bundles — entity data,
// passengers. (Vanilla also ships syncable attributes, velocity, leash
// and equipment in the same bundle.)
func (s *Server) pairEnt(sess *Session, e *Entity) {
	sess.setTracked(e.ID, true)
	_ = s.sendEntityTo(sess, e)
	// Adding an observer must not consume a pending move. The pairing
	// uses the existing shared tracker for a living body. sendEntityTo
	// initializes the baseline if this is the first pairing.
	if e.playerBodyTracker() != nil || (e.Living && e.Type != EntityTypePlayer) {
		return
	}
	e.syncPos = [3]float64{e.X, e.Y, e.Z}
	e.lastYRotB = angleByte(e.Yaw)
	e.lastXRotB = angleByte(e.Pitch)
	e.lastYHeadB = angleByte(e.HeadYaw)
	e.wasOnGround = e.Grounded
	e.PosDirty = false
	e.teleportDelay = 0
}

// unpairEnt drops the pairing — remove_entities, like removePairing.
func (s *Server) unpairEnt(sess *Session, id int32) {
	if !sess.tracksEntity(id) {
		return
	}
	sess.setTracked(id, false)
	_ = sess.write(sess.ids().PlayRemoveEntity, encodeRemove(id))
}

// evalPair applies updatePlayer to one session/entity pair: pair when
// now in range, unpair when now out of it.
func (s *Server) evalPair(sess *Session, e *Entity) {
	tracked := sess.tracksEntity(e.ID)
	ok := s.pairable(sess, e)
	switch {
	case !tracked && ok:
		s.pairEnt(sess, e)
	case tracked && !ok:
		s.unpairEnt(sess, e.ID)
	}
}

// untrackAll drops every pairing the session holds, emitting the
// remove_entities vanilla sends on removePlayer — used by dimension
// changes and disconnects.
func (s *Server) untrackAll(sess *Session) {
	for _, id := range sess.trackedPairs() {
		sess.setTracked(id, false)
		_ = sess.write(sess.ids().PlayRemoveEntity, encodeRemove(id))
	}
}

// entityTrackStep runs the pairing evaluation once per game tick,
// mirroring ChunkMap.updateEntitySections: entities whose 16-block
// section changed re-evaluate against potential viewers, then sessions
// whose own section changed re-evaluate against every entity.
func (s *Server) entityTrackStep() {
	sessions := s.sessions.connectionsInOrder()
	var localUnbound [32]*Entity
	unbound, indexed := s.entities.unboundTracking(localUnbound[:0])
	if !indexed {
		s.entityTrackStepGeneral(sessions)
		return
	}
	bodies := s.flushHot.trackBodies[:0]
	if cap(bodies) < len(sessions) {
		bodies = make([]*Entity, len(sessions))
	} else {
		bodies = bodies[:len(sessions)]
	}
	matched := 0
	s.entities.mu.RLock()
	totalEnts := len(s.entities.byID)
	for i, sess := range sessions {
		var body *Entity
		if id := sess.entityID.Load(); id != 0 {
			if e := s.entities.byID[id]; e != nil && e.javaPlayer == sess {
				body = e
				matched++
			}
		}
		bodies[i] = body
	}
	s.entities.mu.RUnlock()
	if matched+len(unbound) != totalEnts {
		clear(bodies)
		s.flushHot.trackBodies = bodies[:0]
		s.entityTrackStepGeneral(sessions)
		return
	}

	movedBodies := s.flushHot.trackMovedBodies[:0]
	movedViewers := s.flushHot.trackMovedViewers[:0]
	for i, sess := range sessions {
		body := bodies[i]
		playReady := sess.state.Load() == StatePlay && sess.spawned.Load()
		if body == nil && !playReady {
			continue
		}
		x, y, z, _, _, _ := sess.Pos()
		sec := sectOf(x, y, z)
		if body != nil && sec != body.lastSect {
			movedBodies = append(movedBodies, movedBodyEntry{e: body, x: x, y: y, z: z, sec: sec})
		}
		if playReady && sec != sess.lastTrackSect {
			movedViewers = append(movedViewers, movedViewerEntry{sess: sess, x: x, y: y, z: z, sec: sec})
		}
	}
	clear(bodies)
	s.flushHot.trackBodies = bodies[:0]

	span := float64(16 * s.currentViewDistance())
	var scratch [64]*Session
	for _, e := range unbound {
		sec := sectOf(e.X, e.Y, e.Z)
		if sec == e.lastSect {
			continue
		}
		e.lastSect = sec
		viewers := sessions
		if len(sessions) > len(scratch) && span > 0 {
			// Include every former viewer even on a cross-world jump.
			viewers = s.sessions.nearby(e.X, e.Z, span, e.ID, scratch[:0])
		}
		for _, viewer := range viewers {
			s.evalPair(viewer, e)
		}
	}
	for _, mv := range movedBodies {
		mv.e.lastSect = mv.sec
		viewers := sessions
		if len(sessions) > len(scratch) && span > 0 {
			// Include every former viewer even on a cross-world jump.
			viewers = s.sessions.nearby(mv.x, mv.z, span, mv.e.ID, scratch[:0])
		}
		for _, viewer := range viewers {
			s.evalLivePair(viewer, mv.e, mv.x, mv.y, mv.z)
		}
	}
	for _, mv := range movedViewers {
		sess := mv.sess
		sess.lastTrackSect = mv.sec
		if len(sessions) > len(scratch) && span > 0 {
			for _, id := range sess.trackedPairs() {
				e, ok := s.entities.GetPtr(id)
				if !ok {
					continue
				}
				if p := e.javaPlayer; p != nil && p.entityID.Load() == id {
					ex, ey, ez, _, _, _ := p.Pos()
					s.evalLivePair(sess, e, ex, ey, ez)
				} else {
					s.evalPair(sess, e)
				}
			}
			near := s.sessions.nearby(mv.x, mv.z, span, 0, scratch[:0])
			for _, peer := range near {
				if peer == sess {
					continue
				}
				id := peer.entityID.Load()
				if id == 0 {
					continue
				}
				e, ok := s.entities.GetPtr(id)
				if !ok || e.javaPlayer != peer {
					continue
				}
				ex, ey, ez, _, _, _ := peer.Pos()
				s.evalLivePair(sess, e, ex, ey, ez)
			}
			for _, e := range unbound {
				s.evalPair(sess, e)
			}
			continue
		}
		for _, peer := range sessions {
			if peer == sess {
				continue
			}
			id := peer.entityID.Load()
			if id == 0 {
				continue
			}
			e, ok := s.entities.GetPtr(id)
			if !ok || e.javaPlayer != peer {
				continue
			}
			ex, ey, ez, _, _, _ := peer.Pos()
			s.evalLivePair(sess, e, ex, ey, ez)
		}
		for _, e := range unbound {
			s.evalPair(sess, e)
		}
	}
	clear(movedBodies)
	s.flushHot.trackMovedBodies = movedBodies[:0]
	clear(movedViewers)
	s.flushHot.trackMovedViewers = movedViewers[:0]
}

func (s *Server) entityTrackStepGeneral(sessions []*Session) {
	s.entities.mu.RLock()
	ents := make([]*Entity, 0, len(s.entities.byID))
	for _, e := range s.entities.byID {
		ents = append(ents, e)
	}
	s.entities.mu.RUnlock()
	// Live player positions: a player entity's stored coordinates
	// trail the session's, so eval them with the session's own Pos.
	livePos := make(map[int32]*Session, len(sessions))
	for _, sess := range sessions {
		livePos[sess.entityID.Load()] = sess
	}
	span := float64(16 * s.currentViewDistance())
	var scratch [64]*Session
	for _, e := range ents {
		p := livePos[e.ID]
		x, y, z := e.X, e.Y, e.Z
		if p != nil {
			x, y, z, _, _, _ = p.Pos()
		}
		sec := sectOf(x, y, z)
		if sec == e.lastSect {
			continue
		}
		e.lastSect = sec
		viewers := sessions
		if len(sessions) > len(scratch) && span > 0 {
			// Include every former viewer even on a cross-world jump.
			viewers = s.sessions.nearby(x, z, span, e.ID, scratch[:0])
		}
		for _, viewer := range viewers {
			if p == nil {
				s.evalPair(viewer, e)
			} else {
				s.evalLivePair(viewer, e, x, y, z)
			}
		}
	}
	for _, sess := range sessions {
		if sess.state.Load() != StatePlay || !sess.spawned.Load() {
			continue
		}
		x, y, z, _, _, _ := sess.Pos()
		sec := sectOf(x, y, z)
		if sec == sess.lastTrackSect {
			continue
		}
		sess.lastTrackSect = sec
		for _, e := range ents {
			if p := livePos[e.ID]; p != nil {
				ex, ey, ez, _, _, _ := p.Pos()
				s.evalLivePair(sess, e, ex, ey, ez)
			} else {
				s.evalPair(sess, e)
			}
		}
	}
}

func (s *Server) deferTeleportPairing(sess *Session, x, z float64) {
	sess.deferChunkPairing = true
	if sess.beforeTeleportColumns != nil {
		return
	}
	cx, cz := chunkCenterAt(x, z)
	radius := sess.viewRadius(s.currentViewDistance())
	// Old columns can outlive their view while a replacement window
	// is being prepared. They must also be in the departing view.
	sess.sentMu.Lock()
	delivered := make(map[[2]int]bool, len(sess.sent))
	for c, seen := range sess.sent {
		if seen && chunkInTrackingView(cx, cz, radius, c[0], c[1]) {
			delivered[c] = true
		}
	}
	sess.sentMu.Unlock()
	sess.beforeTeleportColumns = delivered
}

// After arrival the viewer can first see entities in the delivered
// columns when the server accepts a movement, even from a passenger.
func (s *Server) refreshMovementTracking(sess *Session) {
	sess.deferChunkPairing = false
	sess.beforeTeleportColumns = nil
	e, _ := s.entities.GetPtr(sess.entityID.Load())
	s.refreshPlayerPairs(sess, e)
}

// A movement can also put the moving player's body in or out of
// range for a stationary viewer. Use the live session coordinates
// without advancing the shared tracker or changing its baseline.
func (s *Server) refreshPlayerPairs(sess *Session, e *Entity) {
	if e != nil && sess.ver.Protocol == ProtocolVersion {
		if e.javaPlayer == sess && s.refreshIndexedPairs(sess, e) {
			return
		}
		x, y, z, _, _, _ := sess.Pos()
		if x != e.X || y != e.Y || z != e.Z {
			live := *e
			live.X, live.Y, live.Z = x, y, z
			e = &live
		}
		s.sessions.Range(func(_, v any) bool {
			if other := v.(*Session); other != sess {
				s.evalPair(other, e)
			}
			return true
		})
	}
	s.retrackSession(sess)
}

// retrackSession re-evaluates every entity against one session — the
// updatePlayerPos path vanilla runs on each client position packet.
func (s *Server) retrackSession(sess *Session) {
	s.entities.mu.RLock()
	ents := make([]*Entity, 0, len(s.entities.byID))
	for _, e := range s.entities.byID {
		ents = append(ents, e)
	}
	s.entities.mu.RUnlock()
	// Resolve live player positions once per pass, as entityTrackStep
	// does. Scanning sessions for each entity costs O(entities * players);
	// this local lookup costs O(entities + players)
	// without maintaining another shared index across login/disconnect.
	livePos := make(map[int32]*Session)
	s.sessions.Range(func(_, v any) bool {
		os := v.(*Session)
		livePos[os.entityID.Load()] = os
		return true
	})
	for _, e := range ents {
		// New columns can arrive between a frozen teleport and this
		// tracker pass. They become eligible on accepted movement.
		if os, ok := livePos[e.ID]; ok {
			x, y, z, _, _, _ := os.Pos()
			if sess.canRefreshPair(e.ID, x, z) {
				s.evalLivePair(sess, e, x, y, z)
			}
		} else if sess.canRefreshPair(e.ID, e.X, e.Z) {
			s.evalPair(sess, e)
		}
	}
}
