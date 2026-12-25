package server

import (
	"cmp"
	"slices"

	"mc-go/internal/nbt"
	"mc-go/internal/world"
)

// Each viewer has a separate delivery clock. Sessions with the same
// visible decorations can share a read-only slice, including across ticks.
type carriedMapView struct {
	markers   []mapInventoryMarker
	fullSent  bool
	dirty     bool
	dirtyTick uint8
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
func (s *Server) applyMapDecorations(inv *[slotCount]ItemStack) {
	filled := world.ItemIDs["filled_map"]
	for _, item := range inv[slotArmorStart:] {
		if item.ID == filled && item.Count > 0 && item.MapID > 0 && item.MapPatch.Decorations != "" {
			s.maps.addItemMarkers(item.MapID-1, item.MapPatch.Decorations)
		}
	}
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
		slices.SortFunc(sessions, func(a, b *Session) int {
			return cmp.Compare(a.entityID.Load(), b.entityID.Load())
		})
		var small [4]mapInventoryMarker
		markers := small[:0]
		if md.tracking {
			for _, sess := range sessions {
				if sess.dimName() == md.dimension {
					if marker, ok := mapPlayerMarker(sess, md.dimension, float64(md.centerX), float64(md.centerZ), md.scale, md.unlimited, gameTime); ok {
						markers = append(markers, marker)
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
		// account for it independently, and views retain only markers and clocks.
		type packetKind struct {
			gameProtocol int32
			full         bool
		}
		var bodies map[packetKind][]byte
		for _, sess := range sessions {
			view := sess.carriedMaps[id]
			if view == nil {
				view = &carriedMapView{}
				sess.carriedMaps[id] = view
			}
			if !view.due(current) {
				continue
			}
			kind := packetKind{gameProtocol: sess.ver.Protocol, full: !view.fullSent}
			body := bodies[kind]
			if body == nil {
				profile, err := sess.javaProfile()
				if err != nil {
					continue
				}
				body, err = mapCarrierPacket(profile, id, md, markers, kind.full)
				if err != nil {
					continue
				}
				if bodies == nil {
					bodies = make(map[packetKind][]byte, 4)
				}
				bodies[kind] = body
			}
			if err := sess.writePlayOnly(sess.ids().PlayMapItemData, body); err == nil {
				view.delivered()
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

func mapCarrierPacket(profile *javaProfile, id int32, md mapData, markers []mapInventoryMarker, full bool) ([]byte, error) {
	update := ClientMapUpdate{ID: id, Scale: byte(md.scale), Locked: md.locked, Decorations: make([]ClientMapDecoration, len(markers))}
	for i, m := range markers {
		update.Decorations[i] = ClientMapDecoration{Type: m.kind, X: int8(m.x), Y: int8(m.z), Rotation: m.rotation}
	}
	if full {
		colors := md.colors
		if colors == nil {
			colors = blankMapColors[:]
		}
		update.Patch = &ClientMapPatch{Width: mapSide, Height: mapSide, Colors: colors}
	}
	return encodeClientMapUpdate(profile, update)
}
