package server

import (
	"maps"
	"reflect"
	"slices"
	"strings"

	"mc-go/internal/nbt"
	"mc-go/internal/world"
)

// Boat positions count the owned roots for each UUID in each physical slot.
type nativeBoatRootPositions map[[16]byte]map[[2]int32]int

func (positions nativeBoatRootPositions) add(id [16]byte, chunk [2]int32) {
	if positions[id] == nil {
		positions[id] = map[[2]int32]int{}
	}
	positions[id][chunk]++
}

func (positions nativeBoatRootPositions) record(row map[string]any, chunk [2]int32) {
	id, _ := row["id"].(string)
	uuid, _ := row["UUID"].([]int32)
	if len(uuid) == 4 && isBoatEntityName(strings.TrimPrefix(id, "minecraft:")) {
		positions.add(uuidFromInts(uuid), chunk)
	}
}

// Only roots actually restored by an existing serializer grant replacement
// authority. All other compounds remain private opaque data at their source.
type nativeEntityRegionState struct {
	dir        string
	generation uint64
	observed   bool
	loadErr    error
	owned      map[[2]int32]bool
	unsettled  map[[2]int32]bool
	opaque     map[[2]int32][]map[string]any
	boatRoots  nativeBoatRootPositions
	pending    map[[2]int][]int32
	parkedAt   int64
}

// These detached primitive receipts belong to a particular successful load
// incarnation. Selected positions also cover failed/partial write repair; they
// do not become the persisted ownership baseline until a job succeeds.
type nativeEntityOwnership struct {
	generation uint64
	owned      map[[2]int32]bool
	selected   map[[2]int32]bool
	boatRoots  nativeBoatRootPositions
}

type nativeEntitySelection struct {
	rows      map[[2]int32][]map[string]any
	ownership nativeEntityOwnership
	err       error
}

func (s *Server) newNativeEntityRegionStateOwned(dim string) *nativeEntityRegionState {
	if s.nativeEntityRegions == nil {
		s.nativeEntityRegions = map[string]*nativeEntityRegionState{}
	}
	s.nativeEntityGeneration++
	state := &nativeEntityRegionState{
		dir: s.WorldDir, generation: s.nativeEntityGeneration, owned: map[[2]int32]bool{},
		unsettled: map[[2]int32]bool{}, opaque: map[[2]int32][]map[string]any{}, boatRoots: nativeBoatRootPositions{},
	}
	s.nativeEntityRegions[dim] = state
	return state
}

func (s *Server) nativeEntityRegionStateOwned(dim string) *nativeEntityRegionState {
	state := s.nativeEntityRegions[dim]
	if state == nil || state.dir != s.WorldDir {
		state = s.newNativeEntityRegionStateOwned(dim)
	}
	return state
}

func (s *Server) nativeBoatColumnActive(dim *dimension, cx, cz int) bool {
	return s.chunkLoaded(dim, cx, cz) || s.forcedChunks[dim.name][chunkLong(cx, cz)]
}

// A native duplicate is available to commands once its own slot is active.
// The eager entity record remains available to the native save and join paths.
func (s *Server) nativeBoatCommandVisible(entity *Entity) bool {
	state := s.nativeEntityRegions[entity.Dim]
	if state == nil || state.dir != s.WorldDir {
		return true
	}
	positions := state.boatRoots[entity.UUID]
	if len(positions) == 0 {
		return true
	}
	cx, cz := chunkCenterAt(entity.X, entity.Z)
	count := positions[[2]int32{int32(cx), int32(cz)}]
	if count == 0 || len(positions) == 1 && count == 1 {
		return true
	}
	kind, _ := EntityTypeName(entity.Type)
	if !isBoatEntityName(kind) {
		return true
	}
	dim := s.dims[entity.Dim]
	return dim != nil && s.nativeBoatColumnActive(dim, cx, cz)
}

// Pending roots participate in native saves, but have no client or
// simulation presence until their own column is admitted. Start performs
// this transition before opening RCON or starting the clock. A standalone
// LoadWorld can still be used for manual world editing and stepping.
func (s *Server) parkNativeRootsOwned() {
	for dim, state := range s.nativeEntityRegions {
		if state.dir != s.WorldDir || len(state.pending) == 0 {
			continue
		}
		state.parkedAt = s.clock.count
		for key, ids := range state.pending {
			if s.forcedChunks[dim][chunkLong(key[0], key[1])] {
				delete(state.pending, key)
				continue
			}
			for _, id := range ids {
				if e, ok := s.entities.GetPtr(id); ok && e.Dim == dim {
					e.awaitingColumn, e.Dormant = true, true
				}
			}
		}
	}
}

func (s *Server) activateNativeWindowOwned(dim *dimension, columns [][2]int) {
	if dim == nil || len(columns) == 0 {
		return
	}
	state := s.nativeEntityRegions[dim.name]
	if state == nil || state.dir != s.WorldDir {
		return
	}
	if len(state.pending) != 0 {
		for _, key := range columns {
			for _, id := range state.pending[key] {
				e, ok := s.entities.GetPtr(id)
				if !ok || !e.awaitingColumn || e.Dim != dim.name {
					continue
				}
				// Effect deadlines, including hidden downgrades, use the local
				// simulation clock. Rebase once, without replaying missed pulses.
				delta := s.clock.count - state.parkedAt
				for id, inst := range e.Effects {
					for p := &inst; p != nil; p = p.hidden {
						if p.expiry >= 0 {
							p.expiry += delta
						}
						p.born += delta
					}
					e.Effects[id] = inst
				}
				e.awaitingColumn, e.Dormant = false, false
			}
			delete(state.pending, key)
		}
	}
	s.discardNativeBoatCopiesOnActivationOwned(dim, func(cx, cz int) bool {
		return slices.Contains(columns, [2]int{cx, cz})
	})
}

// Native region roots are restored eagerly. When more columns become active,
// an active boat keeps the UUID. If every copy is in a single new slot, the
// first record in that slot keeps it.
func (s *Server) discardNativeBoatCopiesOnActivationOwned(dim *dimension, activates func(cx, cz int) bool) {
	if dim == nil {
		return
	}
	state := s.nativeEntityRegions[dim.name]
	if state == nil || state.dir != s.WorldDir || len(state.boatRoots) == 0 {
		return
	}
	groups := map[[16]byte][]*Entity{}
	for uuid, slots := range state.boatRoots {
		for slot, count := range slots {
			if (len(slots) > 1 || count > 1) && activates(int(slot[0]), int(slot[1])) {
				groups[uuid] = nil
				break
			}
		}
	}
	if len(groups) == 0 {
		return
	}
	for _, boat := range s.entities.Live() {
		if copies, relevant := groups[boat.UUID]; relevant {
			groups[boat.UUID] = append(copies, boat)
		}
	}
	var removed []int32
	for uuid, boats := range groups {
		if len(boats) < 2 {
			continue
		}
		kind, _ := EntityTypeName(boats[0].Type)
		if !isBoatEntityName(kind) {
			continue
		}
		remaining := maps.Clone(state.boatRoots[uuid])
		var incoming []int32
		resident := 0
		for _, boat := range boats {
			cx, cz := chunkCenterAt(boat.X, boat.Z)
			slot := [2]int32{int32(cx), int32(cz)}
			if boat.Type != boats[0].Type || boat.Dim != dim.name || boat.Dying ||
				boat.Riding != 0 || len(boat.Passengers) != 0 || remaining[slot] == 0 {
				incoming = nil
				break
			}
			remaining[slot]--
			if s.nativeBoatColumnActive(dim, cx, cz) {
				resident++
			} else if activates(cx, cz) {
				incoming = append(incoming, boat.ID)
			}
		}
		if resident == 1 {
			removed = append(removed, incoming...)
		} else if resident == 0 && len(incoming) > 1 && len(remaining) == 1 {
			for _, count := range remaining {
				if count == 0 {
					// IDs were allocated in record order within the slot.
					slices.Sort(incoming)
					removed = append(removed, incoming[1:]...)
				}
			}
		}
	}
	for _, id := range removed {
		s.entities.Remove(id)
	}
	s.broadcastEntityRemoveIn(dim.name, nil, removed)
}

func nativeEntityRootSaveable(e *Entity) bool {
	if e == nil {
		return false
	}
	name, registered := EntityTypeName(e.Type)
	return registered && (e.Living || isWindCharge(name) || name == "firework_rocket" || name == "tnt" || name == "item" || name == "experience_orb" || name == "end_crystal" || name == "command_block_minecart" || ordinaryVehicle(name))
}

func (s *Server) selectNativeEntityRecordsOwned(dim string, live map[[2]int32][]map[string]any) nativeEntitySelection {
	ownership := nativeEntityOwnership{owned: map[[2]int32]bool{}, selected: map[[2]int32]bool{}, boatRoots: nativeBoatRootPositions{}}
	for chunk, rows := range live {
		ownership.owned[chunk] = true
		ownership.selected[chunk] = true
		for _, row := range rows {
			ownership.boatRoots.record(row, chunk)
		}
	}
	if s.WorldDir == "" {
		return nativeEntitySelection{rows: live, ownership: ownership}
	}
	state := s.nativeEntityRegionStateOwned(dim)
	if !state.observed {
		// A caller may export to an existing directory without loading it first.
		// Unobserved disk roots grant no ownership and must remain opaque.
		chunks, err := world.LoadEntityRegionChunks(world.DimensionDir(s.WorldDir, dim))
		state.observed, state.loadErr = true, err
		if err == nil {
			for chunk, rows := range chunks {
				for _, row := range rows {
					state.opaque[chunk] = append(state.opaque[chunk], cloneNativeNBT(row).(map[string]any))
				}
			}
		}
	}
	ownership.generation = state.generation
	if state.loadErr != nil {
		return nativeEntitySelection{err: state.loadErr}
	}
	for chunk := range state.owned {
		ownership.selected[chunk] = true
	}
	for chunk := range state.unsettled {
		ownership.selected[chunk] = true
	}
	for chunk := range ownership.selected {
		rows := live[chunk]
		for _, opaque := range state.opaque[chunk] {
			rows = append(rows, cloneNativeNBT(opaque).(map[string]any))
		}
		// Presence with an empty list is an explicit old-position tombstone.
		live[chunk] = rows
	}
	return nativeEntitySelection{rows: live, ownership: ownership}
}

func (s *Server) beginNativeEntityWritesOwned(receipts map[string]nativeEntityOwnership) {
	for dim, receipt := range receipts {
		state := s.nativeEntityRegions[dim]
		if state == nil || state.generation != receipt.generation {
			continue
		}
		for chunk := range receipt.selected {
			state.unsettled[chunk] = true
		}
		for id, slots := range receipt.boatRoots {
			known := state.boatRoots[id]
			if known == nil {
				state.boatRoots[id] = maps.Clone(slots)
				continue
			}
			// A partially completed write can leave either version of a slot.
			for chunk, count := range slots {
				known[chunk] = max(known[chunk], count)
			}
		}
	}
}

func (s *Server) completeNativeEntityWritesOwned(receipts map[string]nativeEntityOwnership) {
	for dim, receipt := range receipts {
		state := s.nativeEntityRegions[dim]
		if state == nil || state.generation != receipt.generation {
			continue
		}
		state.owned = map[[2]int32]bool{}
		for chunk := range receipt.owned {
			state.owned[chunk] = true
		}
		for chunk := range receipt.selected {
			delete(state.unsettled, chunk)
		}
		state.boatRoots = receipt.boatRoots
	}
}

// A partially understood passenger tree is one opaque persistence unit. Do not
// hydrate its known root: ownership of that root would otherwise erase unknown
// descendants when the live passenger list is serialized or the root is removed.
func nativeEntityCompositeRestorable(root map[string]any) bool {
	pending := []map[string]any{root}
	for len(pending) > 0 {
		node := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		raw, exists := node["Passengers"]
		if !exists {
			continue
		}
		list, ok := raw.(nbt.List)
		if !ok {
			return false
		}
		if len(list.Items) == 0 {
			continue
		}
		name, _ := node["id"].(string)
		if !nativePassengerTreeName(strings.TrimPrefix(name, "minecraft:")) {
			return false
		}
		for _, value := range list.Items {
			child, ok := value.(map[string]any)
			if !ok {
				return false
			}
			name, _ := child["id"].(string)
			name = strings.TrimPrefix(name, "minecraft:")
			// Native recursive loading skips an unregistered entity node;
			// it does not prevent valid siblings from being admitted. Registered
			// types with unsupported serializers still make this tree opaque.
			if _, registered := EntityTypeID(name); !registered {
				continue
			}
			if !nativePassengerTreeName(name) {
				return false
			}
			pending = append(pending, child)
		}
	}
	return true
}

// Capability is checked before hydration: factory support alone does not imply
// a serializer owns this root (notably clouds and markers).
func nativeEntityRootNameRestorable(save map[string]any) bool {
	id, _ := save["id"].(string)
	name := strings.TrimPrefix(id, "minecraft:")
	if name == "firework_rocket" {
		// Before taking ownership, verify that the item can survive a
		// native round trip. Retain unsupported payloads as opaque roots.
		if raw, present := save["FireworksItem"]; present {
			stack := savedEntityStack(raw)
			return !stack.Empty() && reflect.DeepEqual(raw, itemNBT(stack))
		}
		return true
	}
	// Keep an unknown displayed block intact until its registry entry
	// can be represented. Missing state loads as the default TNT block.
	if name == "tnt" {
		if value, present := save["block_state"]; present {
			_, ok := readEntityBlockState(value)
			return ok
		}
		return true
	}
	return isWindCharge(name) || name == "item" || name == "experience_orb" || name == "end_crystal" || name == "ender_dragon" || name == "command_block_minecart" || nativePassengerTreeName(name)
}
