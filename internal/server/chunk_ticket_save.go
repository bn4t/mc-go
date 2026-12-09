package server

import (
	"errors"
	"log"
	"os"
	"path/filepath"
	"slices"

	"mc-go/internal/nbt"
	"mc-go/internal/world"
)

const nativeForcedTicketType = "minecraft:forced"
const nativeForcedTicketLevel = int32(31)

func nativeChunkTicketsPath(dir, dimension string) string {
	return filepath.Join(world.DimensionDir(dir, dimension), "data", "minecraft", "chunk_tickets.dat")
}

func nativeForcedChunk(item any) (int64, bool) {
	ticket, _ := item.(map[string]any)
	pos, _ := ticket["chunk_pos"].([]int32)
	if ticket["type"] != nativeForcedTicketType || ticket["level"] != nativeForcedTicketLevel || len(pos) != 2 {
		return 0, false
	}
	return chunkLong(int(pos[0]), int(pos[1])), true
}

func (s *Server) loadNativeForcedChunks(dimension string) {
	path := nativeChunkTicketsPath(s.WorldDir, dimension)
	data, err := readNativeSavedDataPayload(path)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			log.Printf("load chunk tickets %s: %v", path, err)
		}
		return
	}
	tickets, _ := data["tickets"].(nbt.List)
	for _, item := range tickets.Items {
		if chunk, ok := nativeForcedChunk(item); ok {
			s.forceLoadSet(dimension)[chunk] = true
		}
	}
}

func (s *Server) captureNativeForcedChunks(dimension string) []int64 {
	var chunks []int64
	for chunk, forced := range s.forcedChunks[dimension] {
		if forced {
			chunks = append(chunks, chunk)
		}
	}
	slices.Sort(chunks)
	return chunks
}

func writeNativeForcedChunks(dir, dimension string, chunks []int64) error {
	path := nativeChunkTicketsPath(dir, dimension)
	data, err := readNativeSavedDataPayload(path)
	if err != nil {
		var pathErr *os.PathError
		if errors.As(err, &pathErr) && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		data = make(map[string]any)
	}
	prior, _ := data["tickets"].(nbt.List)
	tickets := nbt.List{Elem: nbt.TagCompound}
	for _, item := range prior.Items {
		if row, ok := item.(map[string]any); ok {
			if _, forced := nativeForcedChunk(row); !forced {
				tickets.Items = append(tickets.Items, row)
			}
		}
	}
	for _, chunk := range chunks {
		tickets.Items = append(tickets.Items, map[string]any{
			"chunk_pos": []int32{int32(chunk), int32(chunk >> 32)},
			"level":     nativeForcedTicketLevel,
			"type":      nativeForcedTicketType,
		})
	}
	if len(tickets.Items) == 0 {
		delete(data, "tickets")
	} else {
		data["tickets"] = tickets
	}
	return writeNativeSavedDataPayload(path, data)
}
