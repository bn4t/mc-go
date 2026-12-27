package server

import (
	"cmp"
	"math"
	"slices"

	"mc-go/internal/nbt"
	"mc-go/internal/world"
)

// Each viewer has a separate delivery clock. Sessions with the same
// visible decorations can share a read-only slice, including across ticks.
type carriedMapView struct {
	markerOrder int // previous one-based place in this map's player markers
	held, step  uint8
	pending     mapBounds
	markers     []mapInventoryMarker
	fullSent    bool
	dirty       bool
	dirtyTick   uint8
}

// The first update includes pixels. After that the decoration counter
// advances only on ticks with a pending change, even if the player stops.
func (v *carriedMapView) due(markers []mapInventoryMarker) bool {
	if !slices.Equal(v.markers, markers) {
		v.markers = markers
		v.dirty = true
	}
	if !v.fullSent {
		return true
	}
	if !v.dirty {
		return false
	}
	if v.dirtyTick == 0 {
		return true
	}
	v.dirtyTick = (v.dirtyTick + 1) % 5
	return false
}

func (v *carriedMapView) delivered() {
	v.fullSent = true
	v.dirty = false
	v.dirtyTick = 1
}

// Inspect each decorated copy on inventory changes, including a second
// copy of the same ID with a different set of keys.
// Return all occupied map slots, even if the world does not yet
// have the corresponding map. A later frame can resolve that ID.
func (s *Server) indexInventoryMaps(inv *[slotCount]ItemStack) uint64 {
	var slots uint64
	filled := world.ItemIDs["filled_map"]
	for i := slotArmorStart; i <= slotOffhand; i++ {
		item := &inv[i]
		if item.ID != filled || item.Count <= 0 || item.MapID <= 0 {
			continue
		}
		slots |= 1 << i
		if item.MapPatch.Decorations != "" {
			s.maps.addItemMarkers(item.MapID-1, item.MapPatch.Decorations)
		}
	}
	return slots
}

// Existing markers keep their insertion order. New and returning
// carriers follow them, even when their player joined the server first.
// Use the entity ID only to order arrivals in the same frame.
func sortMapCarriers(sessions []*Session, id int32) {
	slices.SortFunc(sessions, func(a, b *Session) int {
		x := cmp.Or(a.carriedMaps[id].markerOrder, math.MaxInt)
		y := cmp.Or(b.carriedMaps[id].markerOrder, math.MaxInt)
		if x != y {
			return cmp.Compare(x, y)
		}
		return cmp.Compare(a.entityID.Load(), b.entityID.Load())
	})
}

// updateMapCarriers runs on the simulation owner after inventory
// snapshots. A map is sent only to a player carrying its ID.
func (s *Server) updateMapCarriers(carriers map[int32][]*Session) {
	if len(carriers) == 0 {
		return
	}
	gameTime := s.gameTime()
	for id, sessions := range carriers {
		md, ok := s.maps.get(id)
		if !ok {
			continue
		}
		for _, sess := range sessions {
			if sess.carriedMaps[id] == nil {
				sess.carriedMaps[id] = &carriedMapView{}
			}
		}
		sortMapCarriers(sessions, id)
		var changed mapBounds
		if !md.locked {
			md, changed = s.renderCarriedMap(id, md, sessions)
		}
		var small [4]mapInventoryMarker
		markers := small[:0]
		if md.tracking {
			for _, sess := range sessions {
				view := sess.carriedMaps[id]
				view.markerOrder = 0
				if sess.dimName() == md.dimension {
					if marker, ok := mapPlayerMarker(sess, md.dimension, float64(md.centerX), float64(md.centerZ), md.scale, md.unlimited, gameTime); ok {
						markers = append(markers, marker)
						view.markerOrder = len(markers)
					}
				}
			}
		}

		for _, target := range md.targets {
			markers = append(markers, target.marker)
		}
		var current []mapInventoryMarker
		for _, sess := range sessions {
			if v := sess.carriedMaps[id]; v != nil && slices.Equal(v.markers, markers) {
				current = v.markers
				break
			}
		}
		if current == nil && len(markers) > 0 {
			current = slices.Clone(markers)
		}

		// A body is shared only for this update. The outbound queues
		// account for it independently. A failed write leaves the rectangle pending.
		type packetKind struct {
			gameProtocol int32
			decorations  bool
			area         mapBounds
		}
		var bodies map[packetKind][]byte
		for _, sess := range sessions {
			view := sess.carriedMaps[id]
			view.pending.include(changed)
			if !view.fullSent {
				view.pending = mapBounds{0, 0, mapSide, mapSide}
			}
			sendMarkers := view.due(current)
			if !sendMarkers && view.pending.x1 == 0 {
				continue
			}
			kind := packetKind{gameProtocol: sess.ver.Protocol, area: view.pending, decorations: sendMarkers}
			body := bodies[kind]
			if body == nil {
				profile, err := sess.javaProfile()
				if err != nil {
					continue
				}
				body, err = mapCarrierPacket(profile, id, md, markers, kind.decorations, kind.area)
				if err != nil {
					continue
				}
				if bodies == nil {
					bodies = make(map[packetKind][]byte, 4)
				}
				bodies[kind] = body
			}
			if err := sess.writePlayOnly(sess.ids().PlayMapItemData, body); err == nil {
				view.pending = mapBounds{}
				if sendMarkers {
					view.delivered()
				}
			}
		}
	}
}

// Item markers are added when a copy is carried. They are shared by
// map ID for the lifetime of the loaded record, but stay on the item in
// native saves. Keep published slices immutable for concurrent snapshots.
type mapTarget struct {
	key    string
	marker mapInventoryMarker
}

func (ms *mapStore) addItemMarkers(id int32, encoded itemCustomData) {
	decorations := encoded.compound()
	if len(decorations) == 0 {
		return
	}
	ms.mu.Lock()
	defer ms.mu.Unlock()
	md, ok := ms.data[id]
	if !ok {
		return
	}
	seen := make(map[string]bool, len(md.targets))
	for _, target := range md.targets {
		seen[target.key] = true
	}
	var added []mapTarget
	for _, key := range nbt.OrderedKeys(decorations) {
		if seen[key] {
			continue
		}
		v, _ := decorations[key].(map[string]any)
		kind, k := v["type"].(string)
		x, xOK := v["x"].(float64)
		z, zOK := v["z"].(float64)
		heading, h := v["rotation"].(float32)
		if !k || !xOK || !zOK || !h {
			continue
		}
		dx, dz := mapOffsets(x, z, float64(md.centerX), float64(md.centerZ), md.scale)
		if outsideMap(dx, dz) && !md.unlimited {
			continue
		}
		added = append(added, mapTarget{key, mapInventoryMarker{kind, mapMarkerCoordinate(dx), mapMarkerCoordinate(dz), mapRotation(float64(heading))}})
	}
	if len(added) != 0 {
		md.targets = append(slices.Clip(md.targets), added...)
		ms.data[id] = md
	}
}

func (md mapData) isExplorationMap() bool {
	for _, pin := range md.targets {
		if _, explorer := explorerMarkerColor(pin.marker.kind); explorer {
			return true
		}
	}
	return false
}

func mapOffsets(x, z, cx, cz float64, scale int32) (float32, float32) {
	width := float32(int32(1) << scale)
	return float32(x-cx) / width, float32(z-cz) / width
}

func outsideMap(dx, dz float32) bool { return dx < -63 || dx > 63 || dz < -63 || dz > 63 }

func mapRotation(heading float64) byte {
	if heading < 0 {
		heading -= 8
	} else {
		heading += 8
	}
	return byte(int32(heading*16/360)) & 15
}

func mapPlayerMarker(sess *Session, dimension string, cx, cz float64, scale int32, unlimited bool, gameTime int64) (mapInventoryMarker, bool) {
	x, _, z, yaw, _, _ := sess.Pos()
	dx, dz := mapOffsets(x, z, cx, cz, scale)
	kind := "minecraft:player"
	var rotation byte
	switch {
	case abs(float64(dx)) >= 320 || abs(float64(dz)) >= 320:
		if !unlimited {
			return mapInventoryMarker{}, false
		}
		kind = "minecraft:player_off_limits"
	case outsideMap(dx, dz):
		kind = "minecraft:player_off_map"
	case dimension == dimNether:
		step := int32(gameTime / 10)
		rotation = byte((step*step*34187121 + step*121) >> 15 & 15)
	default:
		rotation = mapRotation(float64(yaw))
	}
	return mapInventoryMarker{kind, mapMarkerCoordinate(dx), mapMarkerCoordinate(dz), rotation}, true
}

// Updates from several hands (or a previously unqueued packet) share
// the smallest enclosing rectangle. Coordinates use half-open bounds.
type mapBounds struct{ x0, z0, x1, z1 int }

func (b *mapBounds) include(r mapBounds) {
	if r.x1 == 0 {
		return
	}
	if b.x1 == 0 {
		*b = r
		return
	}
	b.x0 = min(b.x0, r.x0)
	b.z0 = min(b.z0, r.z0)
	b.x1 = max(b.x1, r.x1)
	b.z1 = max(b.z1, r.z1)
}

func (b mapBounds) patch(colors []byte) *ClientMapPatch {
	if b.x1 == 0 {
		return nil
	}
	if colors == nil {
		colors = blankMapColors[:]
	}
	w, h := b.x1-b.x0, b.z1-b.z0
	var pixels []byte
	if w == mapSide {
		pixels = colors[b.z0*mapSide : b.z1*mapSide]
	} else {
		pixels = make([]byte, 0, w*h)
		for z := b.z0; z < b.z1; z++ {
			pixels = append(pixels, colors[z*mapSide+b.x0:z*mapSide+b.x1]...)
		}
	}
	return &ClientMapPatch{StartX: b.x0, StartY: b.z0, Width: w, Height: h, Colors: pixels}
}

func mapCarrierPacket(profile *javaProfile, id int32, md mapData, markers []mapInventoryMarker, decorations bool, area mapBounds) ([]byte, error) {
	update := ClientMapUpdate{ID: id, Scale: byte(md.scale), Locked: md.locked}
	if decorations {
		update.Decorations = make([]ClientMapDecoration, len(markers))
		for i, m := range markers {
			update.Decorations[i] = ClientMapDecoration{Type: m.kind, X: int8(m.x), Y: int8(m.z), Rotation: m.rotation}
		}
	}
	update.Patch = area.patch(md.colors)
	return encodeClientMapUpdate(profile, update)
}
