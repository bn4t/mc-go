package server

import (
	"math"
	"slices"
	"sync"

	"mc-go/internal/nbt"
	"mc-go/internal/world"
)

// A map ID belongs to the world, while its terrain belongs to one
// dimension. Published records are immutable so a save worker and a
// derived map may share their pixel and marker values.
type mapData struct {
	targets                     []mapTarget
	dimension                   string
	centerX, centerZ            int32
	scale                       int32
	locked, tracking, unlimited bool
	colors                      []byte
	banners, frames             nbt.List
	first                       *initialMapSnapshot
}

type initialMapSnapshot struct {
	owner            int64
	centerX, centerZ float64
}

type mapInventoryKey struct {
	dimension *dimension
	id        int32
}

type mapInventoryMarker struct {
	kind           string
	x, z, rotation byte
}

type mapInventoryView struct {
	origin    *initialMapSnapshot
	marker    mapInventoryMarker
	dirty     bool
	dirtyTick uint8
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

func (ms *mapStore) inventorySnapshot(id int32, owner int64) (*initialMapSnapshot, bool) {
	ms.mu.Lock()
	defer ms.mu.Unlock()
	data := ms.data[id]
	shared := data.locked || len(data.targets) != 0
	first := data.first
	if first == nil || first.owner != owner {
		return nil, shared
	}
	data.first = nil
	ms.data[id] = data
	return first, shared
}

func (ms *mapStore) create(dimension string, x, z int32, owner int64) int32 {
	ms.mu.Lock()
	defer ms.mu.Unlock()
	data := freshMapData(dimension, x, z, 0, true, false)
	data.first = &initialMapSnapshot{owner: owner, centerX: float64(data.centerX), centerZ: float64(data.centerZ)}
	return ms.putLocked(data)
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
	md.first = nil
	return ms.putLocked(md)
}

// useEmptyMap is EmptyMapItem.use: the hand's empty map becomes a
// filled_map keyed to a new scale-0 data entry, playing
// ui.cartography_table.take_result at the player.
func (s *Server) useEmptyMap(sess *Session, st ItemStack, slot int16) {
	d := sess.dimension()
	x, _, z, _, _, _ := sess.Pos()
	id := s.maps.create(d.name, int32(math.Floor(x)), int32(math.Floor(z)), sess.id)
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
	if w == nil && sess.ver.Protocol == ProtocolVersion {
		// A changed hand triggers one full refresh, including the filled
		// map in storage if a stack of empty maps remains. In Creative
		// the hand is unchanged and only the new storage slot is sent.
		creative := sess.mode() == GameModeCreative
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
			if creative {
				for _, u := range updates {
					s.sendPlayerPickupSlot(sess, u.slot, u.stack)
				}
			}
		}
		if !creative {
			_ = s.sendInventorySnapshot(sess)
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

// syncInventoryMaps emits fresh unselected map snapshots and subsequent
// decoration-only updates. Selected maps need a terrain color update.
func (s *Server) syncInventoryMaps(sess *Session, inv *[slotCount]ItemStack) {
	d := sess.dimension()
	mainHandID := inv[invSlotForHotbar(sess.held.Load())].MapID
	offHandID := inv[slotOffhand].MapID
	var ids [slotCount]int32
	var count int
	filled := world.ItemIDs["filled_map"]
	for slot := slotArmorStart; slot <= slotOffhand; slot++ {
		it := &inv[slot]
		if it.ID != filled || it.Count <= 0 || it.MapID <= 0 {
			continue
		}
		id := it.MapID - 1
		if slices.Contains(ids[:count], id) {
			continue
		}
		ids[count] = id
		count++
		key := mapInventoryKey{d, id}
		first, shared := s.maps.inventorySnapshot(id, sess.id)
		if shared {
			if sess.carriedMaps == nil {
				sess.carriedMaps = make(map[int32]*carriedMapView)
			}
			if _, exists := sess.carriedMaps[id]; !exists {
				sess.carriedMaps[id] = nil
			}
			delete(sess.inventoryMaps, key)
			continue
		}
		if it.MapID == mainHandID || it.MapID == offHandID {
			continue
		}
		if first != nil {
			marker := s.inventoryMapMarker(sess, d, first)
			s.sendInventoryMap(sess, id, marker, true)
			if sess.ver.Protocol == ProtocolVersion {
				if sess.inventoryMaps == nil {
					sess.inventoryMaps = make(map[mapInventoryKey]mapInventoryView)
				}
				sess.inventoryMaps[key] = mapInventoryView{origin: first, marker: marker, dirtyTick: 1}
			}
			continue
		}
		if view, ok := sess.inventoryMaps[key]; ok {
			marker := s.inventoryMapMarker(sess, d, view.origin)
			if marker != view.marker {
				view.marker, view.dirty = marker, true
			}
			if view.dirty {
				if view.dirtyTick == 0 {
					s.sendInventoryMap(sess, id, marker, false)
					view.dirty = false
				}
				view.dirtyTick = (view.dirtyTick + 1) % 5
				sess.inventoryMaps[key] = view
			}
		}
	}
	for id := range sess.carriedMaps {
		if !slices.Contains(ids[:count], id) {
			delete(sess.carriedMaps, id)
		}
	}
	for key := range sess.inventoryMaps {
		if key.dimension != d || !slices.Contains(ids[:count], key.id) {
			delete(sess.inventoryMaps, key)
		}
	}
}

func (s *Server) inventoryMapMarker(sess *Session, d *dimension, first *initialMapSnapshot) mapInventoryMarker {
	marker, _ := mapPlayerMarker(sess, d.name, first.centerX, first.centerZ, 0, false, s.gameTime())
	return marker
}

func (s *Server) sendInventoryMap(sess *Session, id int32, marker mapInventoryMarker, initial bool) {
	profile, err := sess.javaProfile()
	if err != nil {
		return
	}
	update := ClientMapUpdate{ID: id, Decorations: []ClientMapDecoration{}}
	if marker.kind != "" {
		update.Decorations = []ClientMapDecoration{{
			Type: marker.kind, X: int8(marker.x), Y: int8(marker.z), Rotation: marker.rotation,
		}}
	}
	if initial {
		update.Patch = &ClientMapPatch{Width: mapSide, Height: mapSide, Colors: blankMapColors[:]}
	}
	body, err := encodeClientMapUpdate(profile, update)
	if err == nil {
		_ = sess.write(sess.ids().PlayMapItemData, body)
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
