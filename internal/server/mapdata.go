package server

import (
	"math"
	"slices"
	"sync"

	"mc-go/internal/protocol"
	"mc-go/internal/world"
)

// Maps carry two component values on the wire: minecraft:map_id (a
// VarInt MapId) and minecraft:map_post_processing (a VarInt enum —
// lock 0, scale 1 — that resolves when a cartography result is
// taken). Everything else about a map lives server-side in the
// level's data storage, including the first color snapshot of a fresh map.
//
// Measured on 26.2 (MapItem, EmptyMapItem, MapItemSavedData bytecode):
//   - EmptyMapItem.use: consume(1), award item_used, play
//     ui.cartography_table.take_result at the player's own position,
//     then MapItem.create → createNewSavedData → getFreeMapId + a
//     createFresh entry (player block pos, scale 0, unlocked). An
//     emptied hand becomes the filled map; a leftover empty-map stack
//     keeps it and the filled map lands in the inventory instead.
//   - scaleMap/lockMap: getFreeMapId + setMapData(scaled()/locked())
//     + rewrite the stack's map_id — the post-processing component is
//     gone by then (onCraftedPostProcess removed it first).

type mapData struct {
	scale  int32
	locked bool
	first  *initialMapSnapshot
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

// mapStore is a dimension's MapIdDataStorage: a free-id counter and
// the per-id data, both guarded because use paths and menu clicks run
// on different goroutines.
type mapStore struct {
	mu   sync.Mutex
	next int32
	data map[int32]mapData
}

// create stores a fresh scale-0 unlocked entry and returns its id.
func (ms *mapStore) create(owner int64, x, z float64) int32 {
	ms.mu.Lock()
	defer ms.mu.Unlock()
	if ms.data == nil {
		ms.data = map[int32]mapData{}
	}
	id := ms.next
	ms.next++
	ms.data[id] = mapData{first: &initialMapSnapshot{
		owner:   owner,
		centerX: math.Floor((x+64)/128) * 128,
		centerZ: math.Floor((z+64)/128) * 128,
	}}
	return id
}

func (ms *mapStore) takeInitialSnapshot(id int32, owner int64) *initialMapSnapshot {
	ms.mu.Lock()
	defer ms.mu.Unlock()
	data := ms.data[id]
	first := data.first
	if first == nil || first.owner != owner {
		return nil
	}
	data.first = nil
	ms.data[id] = data
	return first
}

// get reads one id's data; a stack carrying a never-created map_id
// has no saved data, which the cartography recipes treat as no result.
func (ms *mapStore) get(id int32) (mapData, bool) {
	ms.mu.Lock()
	defer ms.mu.Unlock()
	md, ok := ms.data[id]
	return md, ok
}

// derive stores src's data under a fresh id with the post-processing
// mutation applied — scale+1 for mapPostScale, locked for
// mapPostLock. A missing source id leaves the stack's map_id
// untouched, matching scaleMap/lockMap's null-data bail.
func (ms *mapStore) derive(src int32, post int32) int32 {
	ms.mu.Lock()
	defer ms.mu.Unlock()
	md, ok := ms.data[src]
	if !ok {
		return -1
	}
	switch post {
	case mapPostScale:
		md.scale++
	case mapPostLock:
		md.locked = true
	}
	md.first = nil
	nid := ms.next
	ms.next++
	ms.data[nid] = md
	return nid
}

// useEmptyMap is EmptyMapItem.use: the hand's empty map becomes a
// filled_map keyed to a new scale-0 data entry, playing
// ui.cartography_table.take_result at the player.
func (s *Server) useEmptyMap(sess *Session, st ItemStack, slot int16) {
	if sess.mode() != GameModeCreative {
		st.Count--
	}
	d := sess.dimension()
	x, _, z, _, _, _ := sess.Pos()
	filled := ItemStack{ID: int32(world.ItemIDs["filled_map"]), Count: 1}
	filled.MapID = d.maps.create(sess.id, x, z) + 1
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

// syncInventoryMaps emits fresh unselected map snapshots and subsequent
// decoration-only updates. Selected maps need a terrain color update.
func (s *Server) syncInventoryMaps(sess *Session, inv *[slotCount]ItemStack) {
	d := sess.dimension()
	mainHandID := inv[invSlotForHotbar(sess.held.Load())].MapID
	offHandID := inv[slotOffhand].MapID
	var ids [slotCount]int32
	var count int
	for slot := slotMainStart; slot <= slotOffhand; slot++ {
		it := &inv[slot]
		if it.Empty() || it.MapID == 0 {
			continue
		}
		id := it.MapID - 1
		if slices.Contains(ids[:count], id) {
			continue
		}
		ids[count] = id
		count++
		key := mapInventoryKey{d, id}
		first := d.maps.takeInitialSnapshot(id, sess.id)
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
	for key := range sess.inventoryMaps {
		if key.dimension != d || !slices.Contains(ids[:count], key.id) {
			delete(sess.inventoryMaps, key)
		}
	}
}

func (s *Server) inventoryMapMarker(sess *Session, d *dimension, first *initialMapSnapshot) mapInventoryMarker {
	x, _, z, yaw, _, _ := sess.Pos()
	dx, dz := float32(x-first.centerX), float32(z-first.centerZ)
	if abs(float64(dx)) >= 320 || abs(float64(dz)) >= 320 {
		return mapInventoryMarker{}
	}
	kind := "minecraft:player"
	var rotation byte
	if dx < -63 || dx > 63 || dz < -63 || dz > 63 {
		kind = "minecraft:player_off_map"
	} else if d.name == dimNether {
		time := int32(s.gameTime() / 10)
		rotation = byte((time*time*34187121 + time*121) >> 15 & 15)
	} else {
		rotation = byte(int((float64(yaw)+math.Copysign(8, float64(yaw)))*16/360) & 15)
	}
	return mapInventoryMarker{kind, mapMarkerCoordinate(dx), mapMarkerCoordinate(dz), rotation}
}

func (s *Server) sendInventoryMap(sess *Session, id int32, marker mapInventoryMarker, initial bool) {
	profile, err := sess.javaProfile()
	if err != nil {
		return
	}
	var body protocol.Buffer
	body.VarInt(id)
	body.Byte(0)     // fresh map scale
	body.Bool(false) // unlocked
	body.Bool(true)  // decoration list is present, even when empty
	if marker.kind == "" {
		body.VarInt(0)
	} else {
		kindID, err := profile.builtinRegistryID("minecraft:map_decoration_type", marker.kind)
		if err != nil {
			return
		}
		body.VarInt(1)
		body.VarInt(kindID)
		body.Byte(marker.x)
		body.Byte(marker.z)
		body.Byte(marker.rotation)
		body.Bool(false) // no marker label
	}
	if initial {
		const width = 128
		var blank [width * width]byte
		body.Byte(width)
		body.Byte(width)
		body.Byte(0) // starting column
		body.Byte(0) // starting row
		body.VarInt(int32(len(blank)))
		body.Raw(blank[:])
	} else {
		body.Byte(0) // no color patch
	}
	_ = sess.write(sess.ids().PlayMapItemData, body.Bytes())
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
