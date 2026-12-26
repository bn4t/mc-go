package server

import (
	"strconv"
	"strings"
	"time"

	"mc-go/internal/nbt"
)

// numericEntityUUID reads the first four numbers from a UUID list
// or array. Entity UUID fields never use the legacy owner name reader.
func numericEntityUUID(value any) ([16]byte, bool) {
	switch v := value.(type) {
	case []int32:
		if len(v) >= 4 {
			return uuidFromInts(v[:4]), true
		}
	case []byte:
		if len(v) >= 4 {
			return uuidFromInts([]int32{int32(int8(v[0])), int32(int8(v[1])), int32(int8(v[2])), int32(int8(v[3]))}), true
		}
	case []int64:
		if len(v) >= 4 {
			return uuidFromInts([]int32{int32(v[0]), int32(v[1]), int32(v[2]), int32(v[3])}), true
		}
	case nbt.List:
		if len(v.Items) >= 4 {
			var parts [4]int32
			for i, n := range v.Items[:4] {
				part, ok := nbtCodecInt(n)
				if !ok {
					return [16]byte{}, false
				}
				parts[i] = part
			}
			return uuidFromInts(parts[:]), true
		}

	}
	return [16]byte{}, false
}

// The saved Owner reference uses four integers. The loader also accepts
// older names, dashed UUID strings and numeric lists.
func (s *Server) tamableOwner(value any) ([16]byte, bool) {
	v, ok := value.(string)
	if !ok {
		return numericEntityUUID(value)
	}
	if javaStringLength(v) > 16 {
		return savedOwnerUUID(v)
	}
	if v == "" {
		return [16]byte{}, false
	}
	// Use the UUID admitted under the actual spelling when cached.
	// Unknown offline names derive their UUID from the lowercase key.
	key := strings.ToLower(v)
	cache := &s.adminProfiles
	cache.mu.Lock()
	row, ok := cache.profiles[cache.names[key]]
	cache.mu.Unlock()
	if ok && time.Now().Before(row.expiry) {
		return commandEntityUUID(row.UUID)
	}
	if !s.OnlineMode {
		return offlineUUID(key), true
	}
	return [16]byte{}, false
}

// Saved references also accept shorter hex groups, including leading
// zeroes omitted by older writers. Each group supplies its low bits.
func savedOwnerUUID(text string) ([16]byte, bool) {
	if len(text) > 36 {
		return [16]byte{}, false
	}
	fields := strings.Split(text, "-")
	if len(fields) != 5 {
		return [16]byte{}, false
	}
	var id [16]byte
	pos := 0
	for i, width := range [...]int{4, 2, 2, 2, 6} {
		n, err := strconv.ParseInt(fields[i], 16, 64)
		if err != nil {
			return [16]byte{}, false
		}
		for k := width - 1; k >= 0; k-- {
			id[pos+k] = byte(n)
			n >>= 8
		}
		pos += width
	}
	return id, true
}

func (s *Server) assignTamableOwner(e *Entity, owner [16]byte, present bool) {
	if e.tamed != present || e.ownerUUID != owner {
		e.MetaDirty = true
	}
	e.tamed = present
	s.assignAnimalOwner(e, owner, present)
}

func (s *Server) loadMountOwner(e *Entity, value any) {
	owner, present := s.tamableOwner(value)
	e.mountOwnerSet = present
	s.assignAnimalOwner(e, owner, present)
}

func (s *Server) assignAnimalOwner(e *Entity, owner [16]byte, present bool) {
	e.ownerUUID = owner
	e.owner = ""
	if present {
		if player := s.sessionByUUID(owner); player != nil {
			e.owner = player.getName()
		}
	}
}
