package server

import (
	"cmp"
	"slices"

	"mc-go/internal/protocol"
	"mc-go/internal/world"
)

type lockedMapPlayerMarker struct {
	x, z, rotation byte
}

// A receipt is the immutable marker list last queued for a map carrier.
// Carriers share the list when they have seen the same update.
type lockedMapReceipt struct {
	markers []lockedMapPlayerMarker
}

func (s *Server) refreshLockedMapMembership(sess *Session, inv *[slotCount]ItemStack) {
	var membership map[int32]*lockedMapReceipt
	filledMap := world.ItemIDs["filled_map"]
	for _, item := range inv[slotArmorStart:] {
		if item.ID != filledMap || item.Count <= 0 || item.MapID <= 0 {
			continue
		}
		id := item.MapID - 1
		if _, exists := membership[id]; exists {
			continue
		}
		receipt, alreadyHeld := sess.lockedMapMembership[id]
		if !alreadyHeld {
			if md, ok := s.maps.get(id); !ok || !md.locked {
				continue
			}
		}
		if membership == nil {
			membership = make(map[int32]*lockedMapReceipt)
		}
		membership[id] = receipt
	}
	sess.lockedMapMembership = membership
}

// updateLockedMapCarriers runs on the simulation owner after inventory
// snapshots. A map is sent only to a player carrying its ID.
func (s *Server) updateLockedMapCarriers(carriers map[int32][]*Session) {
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
		var small [4]lockedMapPlayerMarker
		markers := small[:0]
		if md.tracking {
			for _, sess := range sessions {
				if sess.dimName() == md.dimension {
					if marker, ok := lockedMapMarker(sess, md, gameTime); ok {
						markers = append(markers, marker)
					}
				}
			}
		}

		var current *lockedMapReceipt
		for _, sess := range sessions {
			receipt := sess.lockedMapMembership[id]
			if receipt != nil && slices.Equal(receipt.markers, markers) {
				current = receipt
				break
			}
		}
		if current == nil {
			current = &lockedMapReceipt{markers: slices.Clone(markers)}
		}

		// A body is shared only for this update. The outbound queues
		// account for it independently, and receipts retain only markers.
		type packetKind struct {
			gameProtocol int32
			full         bool
		}
		var bodies map[packetKind][]byte
		for _, sess := range sessions {
			old := sess.lockedMapMembership[id]
			if old != nil && (old == current || slices.Equal(old.markers, markers)) {
				sess.lockedMapMembership[id] = current
				continue
			}
			kind := packetKind{gameProtocol: sess.ver.Protocol, full: old == nil}
			body := bodies[kind]
			if body == nil {
				profile, err := sess.javaProfile()
				if err != nil {
					continue
				}
				playerKind, err := profile.builtinRegistryID("minecraft:map_decoration_type", "minecraft:player")
				if err != nil {
					continue
				}
				body = lockedMapPacket(id, md, markers, playerKind, kind.full)
				if bodies == nil {
					bodies = make(map[packetKind][]byte, 4)
				}
				bodies[kind] = body
			}
			if err := sess.writePlayOnly(sess.ids().PlayMapItemData, body); err == nil {
				sess.lockedMapMembership[id] = current
			}
		}
	}
}

func lockedMapMarker(sess *Session, md mapData, gameTime int64) (lockedMapPlayerMarker, bool) {
	x, _, z, yaw, _, _ := sess.Pos()
	cellWidth := float32(int32(1) << md.scale)
	dx := float32(x-float64(md.centerX)) / cellWidth
	dz := float32(z-float64(md.centerZ)) / cellWidth
	if dx < -63 || dx > 63 || dz < -63 || dz > 63 {
		return lockedMapPlayerMarker{}, false
	}
	var facing byte
	if md.dimension == "minecraft:the_nether" {
		step := int32(gameTime / 10)
		facing = byte((step*step*34187121 + step*121) >> 15 & 15)
	} else {
		rotation := float64(yaw)
		if yaw < 0 {
			rotation -= 8
		} else {
			rotation += 8
		}
		facing = byte(int32(rotation * 16 / 360))
	}
	// MapDecoration stores the direction as a four-bit turn, even for
	// negative headings returned by the movement path.
	return lockedMapPlayerMarker{x: lockedMapCoordinate(dx), z: lockedMapCoordinate(dz), rotation: facing & 15}, true
}

func lockedMapCoordinate(offset float32) byte {
	if offset <= -63 {
		return 128
	}
	if offset >= 63 {
		return 127
	}
	return byte(int32(float64(offset*2) + 0.5))
}

func lockedMapPacket(id int32, md mapData, markers []lockedMapPlayerMarker, playerKind int32, full bool) []byte {
	var b protocol.Buffer
	if full {
		b.Grow(mapColorCount + 16 + len(markers)*5)
	}
	b.VarInt(id)
	b.Byte(byte(md.scale))
	b.Bool(true)
	b.Bool(true) // A present empty list clears the previous decorations.
	b.VarInt(int32(len(markers)))
	for _, marker := range markers {
		b.VarInt(playerKind)
		b.Byte(marker.x)
		b.Byte(marker.z)
		b.Byte(marker.rotation)
		b.Bool(false)
	}
	if !full {
		b.Byte(0)
		return b.Bytes()
	}
	colors := md.colors
	if colors == nil {
		colors = blankMapColors[:]
	}
	b.Byte(128)
	b.Byte(128)
	b.Byte(0)
	b.Byte(0)
	b.VarInt(mapColorCount)
	b.Raw(colors)
	return b.Bytes()
}
