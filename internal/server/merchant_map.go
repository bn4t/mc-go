package server

import (
	"maps"
	"math"

	"mc-go/internal/world"
	"mc-go/internal/worldgen"
)

// A merchant can select several maps. Stage the destinations alongside
// the private trade RNG so an unsupported later modifier cannot consume
// a map ID, reserve a start or leave a partial batch in the native save.
type merchantMaps struct {
	dim     *dimension
	used    map[worldgen.StructureLocation]bool
	targets []worldgen.StructureLocation
}

// The built-in map trades all use scale 2, scan 100 placement cells and
// skip previously referenced structures. The woodland recipe omits the
// default mansion decoration.
func (m *merchantMaps) prepare(e *Entity, fn map[string]any) (ItemStack, worldgen.StructureLocation, bool) {
	var target worldgen.StructureLocation
	if m.dim == nil || m.dim.terrain == nil || !m.dim.terrain.g.Structures {
		return ItemStack{}, target, true
	}
	destination, _ := fn["destination"].(string)
	marker, _ := fn["decoration"].(string)
	if fn["decoration"] == nil {
		marker = "minecraft:mansion"
	}
	radius := nbtNumberOr(fn["search_radius"], 0)
	if destination == "" || marker == "" || radius != 100 {
		return ItemStack{}, target, false
	}
	g := m.dim.terrain.g
	names, ok := g.StructureTag(destination)
	if !ok || len(names) == 0 {
		return ItemStack{}, target, true
	}
	if m.used == nil {
		m.used = maps.Clone(m.dim.terrain.mapTargets)
		if m.used == nil {
			m.used = map[worldgen.StructureLocation]bool{}
		}
	}
	origin := worldgen.BlockPos{int32(math.Floor(e.X)), int32(math.Floor(e.Y)), int32(math.Floor(e.Z))}
	at, name, found := g.FindUnreferencedStructure(names, origin, radius, m.used)
	if !found {
		return ItemStack{}, target, true
	}
	target = worldgen.StructureLocation{Name: name, At: at}
	decorations, ok := mapDecorations(map[string]any{"+": map[string]any{
		"type": marker, "x": float64(at[0]), "z": float64(at[2]), "rotation": float32(180),
	}})
	if !ok {
		return ItemStack{}, target, false
	}
	color, hasColor := explorerMarkerColor(marker)
	if !hasColor {
		return ItemStack{}, target, false
	}
	// A temporary ID indexes this batch only. Resolve it before exposing
	// any offers to a player or writing a villager.
	item := ItemStack{ID: world.ItemIDs["filled_map"], Count: 1, MapID: int32(len(m.targets) + 1), MapPatch: mapItemPatch{Color: color, ColorSet: true, Decorations: decorations}}
	return item, target, true
}

func explorerMarkerColor(marker string) (int32, bool) {
	var color int32
	switch marker {
	case "minecraft:mansion":
		color = 5393476
	case "minecraft:monument":
		color = 3830373
	case "minecraft:trial_chambers":
		color = 12741452
	case "minecraft:jungle_temple", "minecraft:swamp_hut", "minecraft:village_savanna", "minecraft:village_plains", "minecraft:village_snowy", "minecraft:village_desert", "minecraft:village_taiga":
		color = 10066329
	default:
		return 0, false
	}
	return color, true
}

func (m *merchantMaps) publish(ms *mapStore, offers []merchantOffer, now int64) bool {
	if len(m.targets) == 0 {
		return true
	}
	records := make([]mapData, len(m.targets))
	// Build private, undecorated start records along with the color planes.
	// A missing start must fail before any ID or reference is published.
	starts := make(map[[2]int32]map[string]any)
	for i, target := range m.targets {
		pos := [2]int32{target.At[0] >> 4, target.At[2] >> 4}
		if starts[pos] == nil {
			starts[pos] = m.dim.terrain.g.UnplacedStructureStarts(pos[0], pos[1])
		}
		if starts[pos]["minecraft:"+target.Name] == nil {
			return false
		}
		records[i] = explorerMapData(m.dim.terrain.g, m.dim.name, target.At, 2)
	}
	ms.mu.Lock()
	defer ms.mu.Unlock()
	if ms.next+int64(len(records)) > math.MaxInt32 {
		return false
	}
	base := int32(ms.next)
	for _, record := range records {
		ms.putLocked(record)
	}
	for i := range offers {
		if offers[i].sell.MapID > 0 {
			offers[i].sell.MapID += base
		}
	}
	for _, target := range m.targets {
		x, z := target.At[0]>>4, target.At[2]>>4
		m.dim.w.ReferenceStructure(x, z, "minecraft:"+target.Name, starts[[2]int32{x, z}], now)
	}
	m.dim.terrain.mapTargets = m.used
	return true
}
