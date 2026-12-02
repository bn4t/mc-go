package server

import (
	"log"
	"os"
	"path/filepath"

	"mc-go/internal/world"
)

func nativeBorderPath(dir, dim string) string {
	return filepath.Join(world.DimensionDir(dir, dim), "data", "minecraft", "world_border.dat")
}

// loadWorldBorders runs before level setup and client admission. Missing or
// invalid optional SavedData leaves the dimension on its default border.
func (s *Server) loadWorldBorders() {
	for dim := range s.dims {
		path := nativeBorderPath(s.WorldDir, dim)
		root, err := readPlayerGzipNBT(path)
		if err != nil {
			if !os.IsNotExist(err) {
				log.Printf("load world border %s: %v", path, err)
			}
			continue
		}
		b, ok := decodeNativeBorder(root)
		if !ok {
			log.Printf("load world border %s: invalid SavedData", path)
			continue
		}
		s.borderMu.Lock()
		s.borders[dim] = &b
		s.borderMu.Unlock()
	}
}

func decodeNativeBorder(root any) (border, bool) {
	compound, _ := root.(map[string]any)
	data, _ := compound["data"].(map[string]any)
	x, xOK := nbtDouble(data["center_x"])
	z, zOK := nbtDouble(data["center_z"])
	size, sizeOK := nbtDouble(data["size"])
	target, targetOK := nbtDouble(data["lerp_target"])
	ticks, ticksOK := savedFunctionAge(data["lerp_time"])
	warnBlocks, warnBlocksOK := nbtInt32(data["warning_blocks"])
	warnTicks, warnTicksOK := nbtInt32(data["warning_time"])
	damagePerBlock, damageOK := nbtDouble(data["damage_per_block"])
	damageSafeZone, safeZoneOK := nbtDouble(data["safe_zone"])
	if !xOK || !zOK || !sizeOK || !targetOK || !ticksOK || !warnBlocksOK || !warnTicksOK || !damageOK || !safeZoneOK {
		return border{}, false
	}
	if !borderCenterInRange(x, z) {
		return border{}, false
	}
	b := border{
		centerX: x, centerZ: z, size: size, warnBlocks: warnBlocks, warnTimeTicks: warnTicks,
		damagePerBlock: damagePerBlock, damageSafeZone: damageSafeZone,
	}
	if ticks > 0 {
		b.savedLerpTicks, b.savedLerpTarget = ticks, target
	}
	return b, true
}

func writeNativeBorder(dir, dim string, b border) error {
	target := b.size
	if b.savedLerpTicks > 0 {
		target = b.savedLerpTarget
	}
	root := map[string]any{"DataVersion": int32(world.DataVersion26_2), "data": map[string]any{
		"center_x": b.centerX, "center_z": b.centerZ,
		"size": b.size, "lerp_target": target, "lerp_time": b.savedLerpTicks,
		"warning_blocks": b.warnBlocks, "warning_time": b.warnTimeTicks,
		"damage_per_block": b.damagePerBlock, "safe_zone": b.damageSafeZone,
	}}
	path := nativeBorderPath(dir, dim)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return writePlayerGzipNBT(path, root)
}
