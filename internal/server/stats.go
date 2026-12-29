package server

import (
	"maps"
	"math"
	"math/bits"
	"slices"
	"strconv"
	"strings"

	"mc-go/internal/protocol"
	"mc-go/internal/world"
)

// Player statistics: the per-player counters the client shows in its
// Statistics screen, sent as Award Statistics in reply to Client Status
// action 1 (and pushed again on respawn). Categories and their id
// spaces come from the minecraft:stat_type registry; within a category
// the id is a block, item, entity-type, or custom-stat id.
const (
	statMined     = 0
	statCrafted   = 1
	statUsed      = 2
	statBroken    = 3
	statPickedUp  = 4
	statDropped   = 5
	statKilled    = 6
	statKilledBy  = 7
	statCustom    = 8
	statCategoryN = 9

	// customStatSlots covers all registered minecraft:custom statistic IDs
	// in a dense array + bitset instead of per-increment map lookups.
	customStatSlots = 128
	customStatWords = customStatSlots / 64
)

var (
	customStatPlayTime            int32 = -1
	customStatTotalWorldTime      int32 = -1
	customStatTimeSinceDeath      int32 = -1
	customStatTimeSinceRest       int32 = -1
	customStatSneakTime           int32 = -1
	customStatWalkOneCm           int32 = -1
	customStatSprintOneCm         int32 = -1
	customStatCrouchOneCm         int32 = -1
	customStatFlyOneCm            int32 = -1
	customStatFallOneCm           int32 = -1
	customStatSwimOneCm           int32 = -1
	customStatWalkOnWaterOneCm    int32 = -1
	customStatWalkUnderWaterOneCm int32 = -1
	customStatClimbOneCm          int32 = -1
	customStatAviateOneCm         int32 = -1
	customStatJump                int32 = -1
	customStatCriteriaNames       [customStatSlots]string
)

func init() {
	resolve := func(name string) int32 {
		if id, ok := CustomStatIDs[name]; ok {
			return id
		}
		return -1
	}
	customStatPlayTime = resolve("play_time")
	customStatTotalWorldTime = resolve("total_world_time")
	customStatTimeSinceDeath = resolve("time_since_death")
	customStatTimeSinceRest = resolve("time_since_rest")
	customStatSneakTime = resolve("sneak_time")
	customStatWalkOneCm = resolve("walk_one_cm")
	customStatSprintOneCm = resolve("sprint_one_cm")
	customStatCrouchOneCm = resolve("crouch_one_cm")
	customStatFlyOneCm = resolve("fly_one_cm")
	customStatFallOneCm = resolve("fall_one_cm")
	customStatSwimOneCm = resolve("swim_one_cm")
	customStatWalkOnWaterOneCm = resolve("walk_on_water_one_cm")
	customStatWalkUnderWaterOneCm = resolve("walk_under_water_one_cm")
	customStatClimbOneCm = resolve("climb_one_cm")
	customStatAviateOneCm = resolve("aviate_one_cm")
	customStatJump = resolve("jump")
	for name, id := range CustomStatIDs {
		if uint32(id) < customStatSlots {
			customStatCriteriaNames[id] = "minecraft.custom:minecraft." + name
		}
	}
}

func customStatIDFast(name string) (int32, bool) {
	switch name {
	case "play_time":
		return customStatPlayTime, customStatPlayTime >= 0
	case "total_world_time":
		return customStatTotalWorldTime, customStatTotalWorldTime >= 0
	case "time_since_death":
		return customStatTimeSinceDeath, customStatTimeSinceDeath >= 0
	case "time_since_rest":
		return customStatTimeSinceRest, customStatTimeSinceRest >= 0
	case "sneak_time":
		return customStatSneakTime, customStatSneakTime >= 0
	case "walk_one_cm":
		return customStatWalkOneCm, customStatWalkOneCm >= 0
	case "sprint_one_cm":
		return customStatSprintOneCm, customStatSprintOneCm >= 0
	case "crouch_one_cm":
		return customStatCrouchOneCm, customStatCrouchOneCm >= 0
	case "fly_one_cm":
		return customStatFlyOneCm, customStatFlyOneCm >= 0
	case "fall_one_cm":
		return customStatFallOneCm, customStatFallOneCm >= 0
	case "swim_one_cm":
		return customStatSwimOneCm, customStatSwimOneCm >= 0
	case "walk_on_water_one_cm":
		return customStatWalkOnWaterOneCm, customStatWalkOnWaterOneCm >= 0
	case "walk_under_water_one_cm":
		return customStatWalkUnderWaterOneCm, customStatWalkUnderWaterOneCm >= 0
	case "climb_one_cm":
		return customStatClimbOneCm, customStatClimbOneCm >= 0
	case "aviate_one_cm":
		return customStatAviateOneCm, customStatAviateOneCm >= 0
	case "jump":
		return customStatJump, customStatJump >= 0
	default:
		return CustomStatID(name)
	}
}

// statTypeNames is the stat_type registry name for each category, used
// to build a stat's hashable name.
var statTypeNames = [statCategoryN]string{
	"mined", "crafted", "used", "broken", "picked_up",
	"dropped", "killed", "killed_by", "custom",
}

// statKey identifies one counter.
type statKey struct {
	category int32
	id       int32
}

// statStore is a player's counter table. Two insertion histories are
// kept because the wire order of an Award Statistics packet depends on
// them (see statEmitOrder):
//
//   - insertOrder is first-award order, mirroring the key insertion
//     order of vanilla's Object2IntOpenHashMap stat table.
//   - dirtyOrder is the order keys entered vanilla's dirty HashSet
//     (award order, or markAllDirty's table iteration at join/respawn).
//
// Registered minecraft:custom counters (0 <= id < customStatSlots) live
// in dense arrays and bitsets to avoid per-tick/per-move hash-map work;
// all other categories (and any synthetic out-of-range custom ids) use
// the sparse counts/dirty maps.
type statStore struct {
	customCounts  [customStatSlots]int32
	customSeen    [customStatWords]uint64
	customDirty   [customStatWords]uint64
	counts        map[statKey]int32
	insertOrder   []statKey
	dirty         map[statKey]bool
	dirtyOrder    []statKey
	dirtyCapacity int // retained when a statistics request clears the set
}

func isFastCustomStat(category, id int32) bool {
	return category == statCustom && uint32(id) < customStatSlots
}

func (st *statStore) count(k statKey) (int32, bool) {
	if isFastCustomStat(k.category, k.id) {
		word := uint(k.id) >> 6
		bit := uint64(1) << (uint(k.id) & 63)
		if st.customSeen[word]&bit == 0 {
			return 0, false
		}
		return st.customCounts[k.id], true
	}
	v, ok := st.counts[k]
	return v, ok
}

func (st *statStore) value(k statKey) int32 {
	v, _ := st.count(k)
	return v
}

func (st *statStore) isDirty(k statKey) bool {
	if isFastCustomStat(k.category, k.id) {
		return st.customDirty[uint(k.id)>>6]&(uint64(1)<<(uint(k.id)&63)) != 0
	}
	return st.dirty[k]
}

func (st *statStore) clearDirty() {
	st.customDirty = [customStatWords]uint64{}
	if len(st.dirty) > 0 {
		clear(st.dirty)
	}
	st.dirtyOrder = nil
}

func (st *statStore) hasAny() bool {
	return st.customSeen[0] != 0 || st.customSeen[1] != 0 || len(st.counts) > 0
}

func (st *statStore) totalCount() int {
	return len(st.counts) + bits.OnesCount64(st.customSeen[0]) + bits.OnesCount64(st.customSeen[1])
}

func (st *statStore) snapshot() map[statKey]int32 {
	out := make(map[statKey]int32, st.totalCount())
	for word := range customStatWords {
		mask := st.customSeen[word]
		for mask != 0 {
			bit := bits.TrailingZeros64(mask)
			id := int32(word*64 + bit)
			out[statKey{statCustom, id}] = st.customCounts[id]
			mask &= mask - 1
		}
	}
	for k, v := range st.counts {
		out[k] = v
	}
	return out
}

func (st *statStore) putLoaded(k statKey, value int32) bool {
	if isFastCustomStat(k.category, k.id) {
		word := uint(k.id) >> 6
		bit := uint64(1) << (uint(k.id) & 63)
		seen := st.customSeen[word]&bit != 0
		st.customSeen[word] |= bit
		st.customCounts[k.id] = value
		return seen
	}
	if st.counts == nil {
		st.counts = map[statKey]int32{}
	}
	_, seen := st.counts[k]
	st.counts[k] = value
	return seen
}

// ensureStats lazily builds the store.
func (sess *Session) ensureStats() *statStore {
	if sess.stats == nil {
		sess.stats = &statStore{}
	}
	return sess.stats
}

// restoreSavedStats replays recorded insertion order, then adds any registered
// counters left unlisted by a legacy compact save.
func (st *statStore) restoreSavedStats(p playerPersist) {
	var restored int
	for _, key := range p.StatsOrder {
		k, ok := parseStatPersistKey(key)
		if !ok {
			continue
		}
		value, saved := p.Stats[key]
		seen := st.putLoaded(k, value)
		if saved && !seen {
			restored++
		}
		st.insertOrder = append(st.insertOrder, k)
	}
	if restored == len(p.Stats) {
		return
	}

	for _, key := range slices.Sorted(maps.Keys(p.Stats)) {
		k, ok := parseStatPersistKey(key)
		if !ok {
			continue
		}
		if _, seen := st.count(k); seen {
			continue
		}
		if _, _, registered := statFileName(k); registered {
			st.putLoaded(k, p.Stats[key])
			st.insertOrder = append(st.insertOrder, k)
		}
	}
}

// addStat caps the sum at the largest signed counter. A negative
// saved value can stay negative after an award. Even a counter already
// at the limit goes back in the next statistics response.
func (sess *Session) addStat(category, id, delta int32) {
	if delta != 0 {
		sess.awardStat(category, id, delta)
	}
}

// awardStat also handles an explicit zero award. A hit that took
// no health can create a score or dirty an existing counter.
func (sess *Session) awardStat(category, id, delta int32) {
	if id < 0 {
		return
	}
	if isFastCustomStat(category, id) {
		sess.statMu.Lock()
		st := sess.ensureStats()
		word := uint(id) >> 6
		bit := uint64(1) << (uint(id) & 63)
		prev := st.customCounts[id]
		sum := int64(prev) + int64(delta)
		next := int32(min(sum, math.MaxInt32))
		if st.customSeen[word]&bit == 0 {
			st.customSeen[word] |= bit
			st.insertOrder = append(st.insertOrder, statKey{statCustom, id})
		}
		st.customCounts[id] = next
		if st.customDirty[word]&bit == 0 {
			st.customDirty[word] |= bit
			st.dirtyOrder = append(st.dirtyOrder, statKey{statCustom, id})
		}
		sess.statMu.Unlock()
		// Vanilla's awardStat feeds the scoreboard the raw delta; the
		// stat-store clamp does not carry into the score write.
		sess.server.feedStatCriteria(sess, category, id, delta)
		return
	}
	sess.statMu.Lock()
	st := sess.ensureStats()
	if st.counts == nil {
		st.counts = map[statKey]int32{}
	}
	if st.dirty == nil {
		st.dirty = map[statKey]bool{}
	}
	k := statKey{category, id}
	previous, seen := st.counts[k]
	sum := int64(previous) + int64(delta)
	next := int32(min(sum, math.MaxInt32))
	if !seen {
		st.insertOrder = append(st.insertOrder, k)
	}
	st.counts[k] = next
	if !st.dirty[k] {
		st.dirty[k] = true
		st.dirtyOrder = append(st.dirtyOrder, k)
	}
	sess.statMu.Unlock()
	// Vanilla's awardStat feeds the scoreboard the raw delta; the
	// stat-store clamp does not carry into the score write.
	sess.server.feedStatCriteria(sess, category, id, delta)
}

// setStat forces one counter's value (respawn resets, loads).
// Vanilla's resetStat also zeroes every objective tracking the
// stat — loads run pre-play where that hook stays silent.
func (sess *Session) setStat(category, id, value int32) {
	if isFastCustomStat(category, id) {
		sess.statMu.Lock()
		st := sess.ensureStats()
		word := uint(id) >> 6
		bit := uint64(1) << (uint(id) & 63)
		if st.customSeen[word]&bit == 0 {
			st.customSeen[word] |= bit
			st.insertOrder = append(st.insertOrder, statKey{statCustom, id})
		}
		st.customCounts[id] = value
		if st.customDirty[word]&bit == 0 {
			st.customDirty[word] |= bit
			st.dirtyOrder = append(st.dirtyOrder, statKey{statCustom, id})
		}
		sess.statMu.Unlock()
		if value == 0 && sess.state.Load() == StatePlay {
			sess.server.resetStatCriteria(sess, category, id)
		}
		return
	}
	sess.statMu.Lock()
	st := sess.ensureStats()
	if st.counts == nil {
		st.counts = map[statKey]int32{}
	}
	if st.dirty == nil {
		st.dirty = map[statKey]bool{}
	}
	k := statKey{category, id}
	if _, seen := st.counts[k]; !seen {
		st.insertOrder = append(st.insertOrder, k)
	}
	st.counts[k] = value
	if !st.dirty[k] {
		st.dirty[k] = true
		st.dirtyOrder = append(st.dirtyOrder, k)
	}
	sess.statMu.Unlock()
	if value == 0 && sess.state.Load() == StatePlay {
		sess.server.resetStatCriteria(sess, category, id)
	}
}

// addBlockStat records a statistic about a block; the value is the
// block-registry id (not the block-state id).
func (sess *Session) addBlockStat(category int32, b world.Block, delta int32) {
	name, ok := world.StateOwner(b)
	if !ok {
		return
	}
	id, ok := BlockID(name)
	if !ok {
		return
	}
	sess.addStat(category, id, delta)
}

// addItemStat records a statistic about an item.
func (sess *Session) addItemStat(category int32, itemID int32, delta int32) {
	sess.addStat(category, itemID, delta)
}

// addCustomStat records a custom statistic by short name.
func (sess *Session) addCustomStat(name string, delta int32) {
	if delta == 0 {
		return
	}
	id, ok := customStatIDFast(name)
	if !ok {
		return
	}
	sess.awardStat(statCustom, id, delta)
}

// markAllStatsDirty flags every existing counter dirty, the way
// vanilla's markAllDirty does at join and respawn. Vanilla iterates
// its stat map (a fastutil open hash map), so the dirty set receives
// keys in descending-slot order — that order matters because it feeds
// the wire emit order.
func (sess *Session) markAllStatsDirty() {
	sess.statMu.Lock()
	defer sess.statMu.Unlock()
	st := sess.ensureStats()
	for _, k := range fastutilIterDesc(st.insertOrder) {
		if isFastCustomStat(k.category, k.id) {
			word := uint(k.id) >> 6
			bit := uint64(1) << (uint(k.id) & 63)
			if st.customDirty[word]&bit == 0 {
				st.customDirty[word] |= bit
				st.dirtyOrder = append(st.dirtyOrder, k)
			}
			continue
		}
		if st.dirty == nil {
			st.dirty = map[statKey]bool{}
		}
		if !st.dirty[k] {
			st.dirty[k] = true
			st.dirtyOrder = append(st.dirtyOrder, k)
		}
	}
}

// sendStatistics answers Client Status action 1 with every dirty
// counter, then clears the dirty set. The emit order reproduces
// vanilla's chain: the dirty HashSet is copied (iterating in HashMap
// bucket order), entries are inserted into an Object2IntOpenHashMap in
// that order, and the packet codec iterates the map's slots
// descending.
func (s *Server) sendStatistics(sess *Session) error {
	profile, err := sess.javaProfile()
	if err != nil {
		sess.closeQueue()
		return err
	}
	sess.statMu.Lock()
	st := sess.ensureStats()
	// Keep canonical stores and insertion history unchanged. Omit only
	// known counters the target registry cannot represent, before computing
	// the name-based wire iteration order. Corrupt IDs reject the packet.
	visible := make([]statKey, 0, len(st.dirtyOrder))
	projected := make(map[statKey]statKey, len(st.dirtyOrder))
	for _, key := range st.dirtyOrder {
		wire, representable, err := profile.projectStatistic(key)
		if err != nil {
			sess.statMu.Unlock()
			sess.closeQueue()
			return err
		}
		if representable {
			visible = append(visible, key)
			projected[key] = wire
		}
	}
	order := st.emitOrder(visible)
	var b protocol.Buffer
	b.VarInt(int32(len(order)))
	for _, k := range order {
		b.VarInt(projected[k].category)
		b.VarInt(projected[k].id)
		b.VarInt(st.value(k))
	}
	st.clearDirty()
	sess.statMu.Unlock()
	return sess.write(sess.ids().PlayAwardStats, b.Bytes())
}

func (st *statStore) emitOrder(dirty []statKey) []statKey {
	// The original set keeps its buckets across requests. Copying a
	// smaller batch to a fresh set can put keys back in one bucket.
	// Its ties follow the iteration order of the retained set.
	n := hashMapCap(len(dirty))
	if st.dirtyCapacity > n {
		dirty = javaHashSetIterOrder(dirty, st.dirtyCapacity)
	} else {
		st.dirtyCapacity = n
	}
	return statEmitOrder(dirty)
}

// statEmitOrder computes the wire order for a set of dirty stats:
// Java-HashSet bucket order of the copy, then descending fastutil
// slots of the map that copy inserts into.
func statEmitOrder(dirtyOrder []statKey) []statKey {
	return fastutilIterDesc(javaHashSetIterOrder(dirtyOrder, hashMapCap(len(dirtyOrder))))
}

// statNameHash hashes a stat the way Stat.hashCode does: the Java
// String hash of "locationKey(typeId):locationKey(valueId)" where
// locationKey renders the identifier with '.' for ':'.
func statNameHash(k statKey) uint32 {
	var vname string
	var ok bool
	switch k.category {
	case statMined:
		vname, ok = blockIDName(k.id)
	case statCrafted, statUsed, statBroken, statPickedUp, statDropped:
		vname, ok = world.ItemName(k.id)
	case statKilled, statKilledBy:
		vname, ok = EntityTypeName(k.id)
	case statCustom:
		vname, ok = customStatName(k.id)
	}
	if !ok || k.category < 0 || int(k.category) >= len(statTypeNames) {
		// Unknown value: hash its numeric id — still deterministic,
		// just not the java name (these never reach a real client
		// because only resolvable stats get incremented).
		return uint32(k.category*1000003) ^ uint32(k.id)
	}
	return uint32(javaStringHash("minecraft." + statTypeNames[k.category] + ":minecraft." + vname))
}

// statPersistKey encodes a stat key for the data file.
func statPersistKey(k statKey) string {
	return strconv.Itoa(int(k.category)) + ":" + strconv.Itoa(int(k.id))
}

// parseStatPersistKey reads back a statPersistKey.
func parseStatPersistKey(s string) (statKey, bool) {
	i := strings.IndexByte(s, ':')
	if i < 0 {
		return statKey{}, false
	}
	cat, err1 := strconv.Atoi(s[:i])
	id, err2 := strconv.Atoi(s[i+1:])
	if err1 != nil || err2 != nil {
		return statKey{}, false
	}
	return statKey{int32(cat), int32(id)}, true
}

// hashSpread is java.util.HashMap's supplemental hash.
func hashSpread(h uint32) uint32 { return h ^ (h >> 16) }

// javaHashSetIterOrder orders keys the way iterating a java HashSet
// does: bucket index ascending, insertion order within a bucket. The
// table starts at capacity 16 and doubles whenever size exceeds 3/4 of
// capacity; splits preserve relative order, so bucket-sorting the
// insertion sequence at the final capacity reproduces iteration order.
func javaHashSetIterOrder(keys []statKey, n int) []statKey {
	mask := uint32(n - 1)
	buckets := make([][]statKey, n)
	for _, k := range keys {
		b := hashSpread(statNameHash(k)) & mask
		buckets[b] = append(buckets[b], k)
	}
	out := make([]statKey, 0, len(keys))
	for _, list := range buckets {
		out = append(out, list...)
	}
	return out
}

func fastutilIterDesc(insertOrder []statKey) []statKey {
	return fastutilOpenOrder(insertOrder, statNameHash)
}

// fastutilOpenOrder models the open-addressed map. The first
// 24 entries fit in 32 slots. When the next entry takes the map over
// its limit, collisions in the larger table are settled in descending
// order of the old slots, including the entry that triggered growth.
func fastutilOpenOrder[T any](insertOrder []T, hash func(T) uint32) []T {
	// Store one-based indices so key (0,0) is distinct from an empty slot.
	var initial [32]int
	slots := initial[:]
	hashes := make([]uint32, len(insertOrder))
	insert := func(index int) {
		mask := uint32(len(slots) - 1)
		pos := hashes[index-1] & mask
		for slots[pos] != 0 {
			pos = (pos + 1) & mask
		}
		slots[pos] = index
	}
	for i, k := range insertOrder {
		hashes[i] = uint32(fastutilMix(int32(hash(k))))
		insert(i + 1)
		if i+1 > len(slots)*3/4 {
			old := slots
			slots = make([]int, 2*len(old))
			for _, index := range slices.Backward(old) {
				if index != 0 {
					insert(index)
				}
			}
		}
	}
	out := make([]T, 0, len(insertOrder))
	for _, index := range slices.Backward(slots) {
		if index != 0 {
			out = append(out, insertOrder[index-1])
		}
	}
	return out
}
