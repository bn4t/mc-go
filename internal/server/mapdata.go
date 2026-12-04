package server

import (
	"math"
	"sync"

	"mc-go/internal/nbt"
	"mc-go/internal/world"
)

// A map ID belongs to the world, while its terrain belongs to one
// dimension. Published records are immutable so a save worker and a
// derived map may share their pixel and marker values.
type mapData struct {
	dimension                   string
	centerX, centerZ            int32
	scale                       int32
	locked, tracking, unlimited bool
	colors                      []byte
	banners, frames             nbt.List
}

const mapColorCount = 128 * 128

type mapStore struct {
	mu    sync.Mutex
	next  int64
	data  map[int32]mapData
	dirty map[int32]mapData
}

func freshMapData(dimension string, x, z, scale int32, tracking, unlimited bool) mapData {
	return mapData{
		dimension: dimension, centerX: mapCenter(x, scale), centerZ: mapCenter(z, scale), scale: scale,
		tracking: tracking, unlimited: unlimited,
	}
}

func mapCenter(block, scale int32) int32 {
	width := int64(128) << scale
	offset := int64(block) + 64
	cell := offset / width
	if offset < 0 && offset%width != 0 {
		cell--
	}
	return int32(cell*width + width/2 - 64)
}

func (ms *mapStore) putLocked(md mapData) int32 {
	// A positive component value stores the wire map ID plus one.
	if ms.next >= math.MaxInt32 {
		return -1
	}
	if ms.data == nil {
		ms.data = make(map[int32]mapData)
	}
	if ms.dirty == nil {
		ms.dirty = make(map[int32]mapData)
	}
	id := int32(ms.next)
	ms.next++
	ms.data[id] = md
	ms.dirty[id] = md
	return id
}

func (ms *mapStore) create(dimension string, x, z int32) int32 {
	ms.mu.Lock()
	defer ms.mu.Unlock()
	return ms.putLocked(freshMapData(dimension, x, z, 0, true, false))
}

func (ms *mapStore) get(id int32) (mapData, bool) {
	ms.mu.Lock()
	defer ms.mu.Unlock()
	md, ok := ms.data[id]
	return md, ok
}

func (ms *mapStore) derive(src, post int32) int32 {
	ms.mu.Lock()
	defer ms.mu.Unlock()
	md, ok := ms.data[src]
	if !ok {
		return -1
	}
	switch post {
	case mapPostScale:
		md = freshMapData(md.dimension, md.centerX, md.centerZ, min(md.scale+1, 4), md.tracking, md.unlimited)
	case mapPostLock:
		md.locked = true
		md.frames = nbt.List{}
	default:
		return -1
	}
	return ms.putLocked(md)
}

// useEmptyMap is EmptyMapItem.use: the hand's empty map becomes a
// filled_map keyed to a new scale-0 data entry, playing
// ui.cartography_table.take_result at the player.
func (s *Server) useEmptyMap(sess *Session, st ItemStack, slot int16) {
	d := sess.dimension()
	x, _, z, _, _, _ := sess.Pos()
	id := s.maps.create(d.name, int32(math.Floor(x)), int32(math.Floor(z)))
	if id < 0 {
		return
	}
	if sess.mode() != GameModeCreative {
		st.Count--
	}
	filled := ItemStack{ID: world.ItemIDs["filled_map"], Count: 1, MapID: id + 1}
	sess.addItemStat(statUsed, st.ID, 1)
	if id, ok := SoundEventID("ui.cartography_table.take_result"); ok {
		s.playSoundEntity(d.name, sess.entityID.Load(), id, 7, 1, 1, nil)
	}
	sess.windowMu.Lock()
	w := sess.window
	sess.windowMu.Unlock()
	if st.Empty() {
		// heldItemTransformedTo: the filled map lands in the hand slot.
		s.syncInventorySlot(sess, slot, filled)
		return
	}
	s.syncInventorySlot(sess, slot, st)
	if w != nil {
		s.addStackMenu(sess, w, filled)
	} else if rest, _ := sess.addStack(filled); !rest.Empty() {
		s.dropItemLocked(sess, rest)
	}
}
