package world

import (
	"cmp"
	"math/bits"
	"slices"
	"sync"
)

// Each section records the positions of both vibration sensor blocks.
// Phase, frequency and wiring must still be read at event delivery.
// A cached nil mask means no sensors, the common case. A dimension with
// only empty sections need not allocate any of the 512-byte masks.
type sensorMask [64]uint64

func sensorOffset(p Pos) int {
	return (p.X&15)<<8 | (p.Y&15)<<4 | p.Z&15
}

func (m *sensorMask) has(p Pos) bool {
	i := sensorOffset(p)
	return m != nil && m[i>>6]&(1<<(i&63)) != 0
}

var sensorOwner = int(blockIndexByName["sculk_sensor"])
var calibratedOwner = int(blockIndexByName["calibrated_sculk_sensor"])

func sensorState(b Block) bool {
	owner := ownerIndex(int(b))
	return owner == sensorOwner || owner == calibratedOwner
}

// The cache is optional. Eviction only costs a later rescan. Keep its
// maximum independent of how far players have explored.
const maxSensorSections = 65536

type sensorCache struct {
	mu       sync.RWMutex
	epoch    uint64
	sections map[Pos]*sensorMask
}

func (c *sensorCache) invalidate(p Pos, override *Block) {
	origin := sectionOrigin(p)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.epoch++
	if m, ok := c.sections[origin]; ok && (override == nil || sensorState(*override) != m.has(p)) {
		delete(c.sections, origin)
	}
}

// Never hold a cache lock over a shard or generator call. A concurrent
// edit may overlap this read, but cannot leave a stale entry behind
// after the edit finishes. Published masks are immutable.
func (c *sensorCache) section(w *World, origin Pos) *sensorMask {
	c.mu.RLock()
	m, ok := c.sections[origin]
	epoch := c.epoch
	c.mu.RUnlock()
	if ok {
		return m
	}
	var column [16]Block
	for x := range 16 {
		for z := range 16 {
			w.ReadColumn(Pos{origin.X + x, origin.Y, origin.Z + z}, column[:])
			for y, b := range column {
				if !sensorState(b) {
					continue
				}
				if m == nil {
					m = new(sensorMask)
				}
				i := sensorOffset(Pos{x, y, z})
				m[i>>6] |= 1 << (i & 63)
			}
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if epoch == c.epoch {
		if len(c.sections) >= maxSensorSections {
			for key := range c.sections {
				delete(c.sections, key)
				break
			}
		}
		c.sections[origin] = m
	}
	return m
}

// SculkSensors appends the ordinary and calibrated sensors inside the
// inclusive event box. Visit in absolute X, Y, Z order across sections.
func (w *World) SculkSensors(dst []Pos, min, max Pos) []Pos {
	if w.flatSensorFree && !w.sensorOverrides.Load() {
		return dst
	}
	c := w.sensors.Load()
	for c == nil {
		w.sensors.CompareAndSwap(nil, &sensorCache{sections: make(map[Pos]*sensorMask)})
		c = w.sensors.Load()
	}
	first := len(dst)
	start := sectionOrigin(min)
	for x := start.X; x <= max.X; x += 16 {
		for y := start.Y; y <= max.Y; y += 16 {
			for z := start.Z; z <= max.Z; z += 16 {
				m := c.section(w, Pos{x, y, z})
				if m == nil {
					continue
				}
				for word, b := range m {
					for ; b != 0; b &= b - 1 {
						i := word*64 + bits.TrailingZeros64(b)
						p := Pos{x + (i >> 8), y + ((i >> 4) & 15), z + (i & 15)}
						if p.X >= min.X && p.X <= max.X && p.Y >= min.Y && p.Y <= max.Y && p.Z >= min.Z && p.Z <= max.Z {
							dst = append(dst, p)
						}
					}
				}
			}
		}
	}
	slices.SortFunc(dst[first:], func(a, b Pos) int {
		if a.X != b.X {
			return cmp.Compare(a.X, b.X)
		}
		if a.Y != b.Y {
			return cmp.Compare(a.Y, b.Y)
		}
		return cmp.Compare(a.Z, b.Z)
	})
	return dst
}
