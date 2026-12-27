package server

import (
	"math"
	"math/bits"
	"slices"
	"sync"

	"mc-go/internal/nbt"
	"mc-go/internal/world"
)

// A map ID belongs to the world, while its terrain belongs to one
// dimension. Published records are immutable so a save worker and a
// derived map may share their pixel and marker values.
type mapData struct {
	revision                    int64 // latest native change to this record
	targets                     []mapTarget
	dimension                   string
	centerX, centerZ            int32
	scale                       int32
	locked, tracking, unlimited bool
	colors                      []byte
	banners, frames             nbt.List
}

type mapInventoryMarker struct {
	kind           string
	x, z, rotation byte
}

const mapColorCount = 128 * 128

type mapStore struct {
	revision, indexRevision int64
	mu                      sync.Mutex
	next                    int64
	data                    map[int32]mapData
	dirty                   map[int32]mapData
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
	id := int32(ms.next)
	ms.next++
	ms.publishLocked(id, md)
	ms.indexRevision = ms.revision
	return id
}

// Save workers may still own the previous record. Use a fresh color
// slice for each edit, and keep item-only markers out of native saves.
func (ms *mapStore) publishLocked(id int32, md mapData) {
	ms.revision++
	md.revision = ms.revision
	ms.data[id] = md
	md.targets = nil
	if ms.dirty == nil {
		ms.dirty = make(map[int32]mapData)
	}
	ms.dirty[id] = md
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
	s.applyUseCooldown(sess, st, "map")
	sess.windowMu.Lock()
	w := sess.window
	sess.windowMu.Unlock()
	if sess.ver.Protocol == ProtocolVersion {
		creative := sess.mode() == GameModeCreative
		var changed uint64
		if !creative {
			changed = 1 << slot
		}
		if st.Empty() {
			sess.setStack(slot, filled)
		} else {
			if !creative {
				sess.setStack(slot, st)
			}
			rest, updates := sess.mergePickupStack(filled)
			if !rest.Empty() {
				s.dropItemLocked(sess, rest)
			}
			for _, u := range updates {
				changed |= 1 << u.slot
			}
		}
		// Survival first refreshes the player inventory, even with another
		// menu open. Creative keeps the hand and only broadcasts new slots.
		if !creative {
			_ = s.refreshPlayerInventory(sess, w == nil)
		}
		if w != nil || creative {
			sess.pendingInventoryChanges.Or(changed)
			s.flushInventoryChanges(sess)
		}
		s.fireInventoryChanged(sess)
		return
	}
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

// Keep one delivery clock per viewer and map ID. A second inventory copy
// can select the map without resetting the first copy's color history.
// Recheck hand selection and missing world data every frame. The
// mask and the item contents come from the same detached snapshot.
func (s *Server) syncInventoryMaps(sess *Session) {
	var seen [slotCount]int32
	var n int
	selected := int(invSlotForHotbar(sess.held.Load()))
	for slots := sess.invMapSlots; slots != 0; slots &= slots - 1 {
		slot := bits.TrailingZeros64(slots)
		id := sess.invSnap[slot].MapID - 1
		view := sess.carriedMaps[id]
		if view == nil {
			if _, ok := s.maps.get(id); !ok {
				continue
			}
			view = &carriedMapView{}
			if sess.carriedMaps == nil {
				sess.carriedMaps = make(map[int32]*carriedMapView)
			}
			sess.carriedMaps[id] = view
		}
		if !slices.Contains(seen[:n], id) {
			seen[n] = id
			n++
			view.held = 0
		}
		if slot == selected || slot == slotOffhand {
			view.held++
		}
	}
	for id := range sess.carriedMaps {
		if !slices.Contains(seen[:n], id) {
			delete(sess.carriedMaps, id)
		}
	}
}

func mapMarkerCoordinate(delta float32) byte {
	if delta <= -63 {
		return 128
	}
	if delta >= 63 {
		return 127
	}
	return byte(int(float64(delta*2) + 0.5))
}
