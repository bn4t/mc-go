package server

import (
	"math"
	"strconv"
	"strings"

	"mc-go/internal/worldgen"
)

// locateStructure is LocateCommand.locateStructure in a generated
// dimension: ChunkGenerator.findNearestMapStructure from the source's
// block position within 100 placement cells, reported at the
// structure's locate position with "~" for y and the horizontal
// distance (Mth.floor of the float sqrt of the squared x/z offsets).
// A tag prints as "#tag (structure)". Without a generator (the flat
// world) or with structures off there is nothing to find.
func (s *Server) locateStructure(player, short string, tag bool, printable string) reply {
	sender := s.findSessionByName(player)
	d := s.dims[dimOverworld]
	var x, y, z float64
	if sender != nil {
		d = s.dims[sender.dimName()]
		x, y, z, _, _, _ = sender.Pos()
		if p := sender.execPos; p != nil {
			x, y, z = p[0], p[1], p[2]
		} else if e := sender.execEnt; e != nil && e.mob != nil {
			x, y, z = e.mob.X, e.mob.Y, e.mob.Z
		}
	} else {
		x, y, z = s.WorldSpawn()
	}
	notFound := componentReply(commandError("commands.locate.structure.not_found", printable))
	if d == nil || d.terrain == nil {
		return notFound
	}
	g := d.terrain.g
	names := []string{short}
	if tag {
		var ok bool
		if names, ok = g.StructureTag(short); !ok {
			return notFound
		}
	}
	src := worldgen.BlockPos{int32(math.Floor(x)), int32(math.Floor(y)), int32(math.Floor(z))}
	at, name, ok := g.FindNearestMapStructure(names, src, 100)
	if !ok {
		return notFound
	}
	if tag {
		printable += " (minecraft:" + strings.TrimPrefix(name, "minecraft:") + ")"
	}
	dx, dz := at[0]-src[0], at[2]-src[2]
	dist := int32(math.Floor(float64(float32(math.Sqrt(float64(float32(dx*dx + dz*dz)))))))
	return componentReply(translatable("commands.locate.structure.success",
		nestedCompound{key: "", value: printable},
		locatePosComp(at[0], "~", at[2]),
		nestedCompound{key: "", value: dist}))
}

// locateBiome searches from the effective command source. Tags name the
// selected biome in the result as well as the search argument.
func (s *Server) locateBiome(player string, predicate biomePredicate) reply {
	printable := predicate.name
	if predicate.tag {
		printable = "#" + printable
	}
	notFound := componentReply(commandError("commands.locate.biome.not_found", printable))
	source := s.functionSource(player)
	d := source.dim
	if d == nil || len(predicate.members) == 0 {
		return notFound
	}
	src := worldgen.BlockPos{int32(math.Floor(source.pos[0])), int32(math.Floor(source.pos[1])), int32(math.Floor(source.pos[2]))}
	wanted := make(map[string]bool, len(predicate.members))
	for _, member := range predicate.members {
		wanted[strings.TrimPrefix(member, "minecraft:")] = true
	}
	var at worldgen.BlockPos
	var name string
	if d.terrain != nil {
		var found bool
		at, name, found = d.terrain.g.FindClosestBiome3d(src, 6400, 32, 64, func(biome string) bool { return wanted[biome] })
		if !found {
			return notFound
		}
	} else {
		name = strings.TrimPrefix(d.w.Biome(), "minecraft:")
		if !wanted[name] {
			return notFound
		}
		// The first search sample in a uniform-biome dimension is the
		// source block position with Y clamped to the search bounds.
		at = src
		at[1] = min(max(src[1], int32(d.minY+1)), int32(d.minY+d.height+1))
	}
	if predicate.tag {
		printable += " (" + normalizeID(name) + ")"
	}
	dx, dy, dz := float64(at[0]-src[0]), float64(at[1]-src[1]), float64(at[2]-src[2])
	dist := int32(math.Floor(float64(float32(math.Sqrt(float64(float32(float64(dx*dx) + float64(dy*dy) + float64(dz*dz))))))))
	return componentReply(translatable("commands.locate.biome.success",
		nestedCompound{key: "", value: printable},
		locatePosComp(at[0], strconv.Itoa(int(at[1])), at[2]),
		nestedCompound{key: "", value: dist}))
}
