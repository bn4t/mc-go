package server

import (
	"math"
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

// syncInitialMapSnapshots emits the fresh-map payload on the inventory tick.
// A map in either hand needs terrain sampling before its first snapshot.
func (s *Server) syncInitialMapSnapshots(sess *Session, inv *[slotCount]ItemStack) {
	d := sess.dimension()
	mainHandID := inv[invSlotForHotbar(sess.held.Load())].MapID
	offHandID := inv[slotOffhand].MapID
	for slot := slotMainStart; slot <= slotOffhand; slot++ {
		it := &inv[slot]
		if it.Empty() || it.MapID == 0 {
			continue
		}
		id := it.MapID - 1
		first := d.maps.takeInitialSnapshot(id, sess.id)
		if first != nil && it.MapID != mainHandID && it.MapID != offHandID {
			s.sendInitialMapSnapshot(sess, d, id, first)
		}
	}
}

func (s *Server) sendInitialMapSnapshot(sess *Session, d *dimension, id int32, first *initialMapSnapshot) {
	profile, err := sess.javaProfile()
	if err != nil {
		return
	}
	x, _, z, yaw, _, _ := sess.Pos()
	dx, dz := float32(x-first.centerX), float32(z-first.centerZ)
	var body protocol.Buffer
	body.VarInt(id)
	body.Byte(0)     // fresh map scale
	body.Bool(false) // unlocked
	body.Bool(true)  // decoration list is present, even when empty
	if abs(float64(dx)) >= 320 || abs(float64(dz)) >= 320 {
		body.VarInt(0)
	} else {
		kind := "minecraft:player"
		rotation := byte(0)
		if dx < -63 || dx > 63 || dz < -63 || dz > 63 {
			kind = "minecraft:player_off_map"
		} else if d.name == dimNether {
			time := int32(s.gameTime() / 10)
			rotation = byte((time*time*34187121 + time*121) >> 15 & 15)
		} else {
			rotation = byte(int((float64(yaw)+math.Copysign(8, float64(yaw)))*16/360) & 15)
		}
		kindID, err := profile.builtinRegistryID("minecraft:map_decoration_type", kind)
		if err != nil {
			return
		}
		body.VarInt(1)
		body.VarInt(kindID)
		body.Byte(mapMarkerCoordinate(dx))
		body.Byte(mapMarkerCoordinate(dz))
		body.Byte(rotation)
		body.Bool(false) // no marker label
	}
	const width = 128
	var blank [width * width]byte
	body.Byte(width)
	body.Byte(width)
	body.Byte(0) // starting column
	body.Byte(0) // starting row
	body.VarInt(int32(len(blank)))
	body.Raw(blank[:])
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
