package server

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"mc-go/internal/nbt"
)

const nativeMapIndexFile = "last_id.dat"

var blankMapColors [mapColorCount]byte

func nativeMapDirectory(root string) string {
	return filepath.Join(root, "data", "minecraft", "maps")
}

// Load the map records before Play admission. Menu lookups and item uses
// then operate on memory, including maps brought from another dimension.
func (ms *mapStore) loadNative(root string) error {
	dirPath := nativeMapDirectory(root)
	dir, err := os.Open(dirPath)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer dir.Close()

	var next int64
	indexPath := filepath.Join(dirPath, nativeMapIndexFile)
	if payload, err := readNativeSavedDataPayload(indexPath); err == nil {
		if last, ok := payload["map"].(int32); ok && last >= 0 {
			next = int64(last) + 1
		} else if payload["map"] != nil && payload["map"] != int32(-1) {
			log.Printf("load map index %s: invalid map value", indexPath)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		log.Printf("load map index %s: %v", indexPath, err)
	}

	records := make(map[int32]mapData)
	for {
		entries, err := dir.ReadDir(128)
		for _, entry := range entries {
			name := entry.Name()
			number, ok := strings.CutSuffix(name, ".dat")
			if !ok {
				continue
			}
			id, err := strconv.ParseInt(number, 10, 32)
			if err != nil || id < 0 || strconv.FormatInt(id, 10) != number {
				continue
			}
			// An interrupted save can have written the record before
			// the counter. Reserve the filename even if its data is opaque.
			next = max(next, id+1)
			if !entry.Type().IsRegular() {
				continue
			}
			path := filepath.Join(dirPath, name)
			payload, err := readNativeSavedDataPayload(path)
			if err != nil {
				log.Printf("load map record %s: %v", path, err)
				continue
			}
			record, ok := decodeNativeMap(payload)
			if !ok {
				log.Printf("load map record %s: invalid map data", path)
				continue
			}
			records[int32(id)] = record
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
	}
	ms.mu.Lock()
	ms.data, ms.next = records, next
	ms.dirty = nil
	ms.indexRevision = 0
	ms.mu.Unlock()
	return nil
}

func decodeNativeMap(data map[string]any) (mapData, bool) {
	dimension, dimOK := data["dimension"].(string)
	x, xOK := data["xCenter"].(int32)
	z, zOK := data["zCenter"].(int32)
	colors, colorsOK := data["colors"].([]byte)
	if !dimOK || dimension == "" || !xOK || !zOK || !colorsOK || len(colors) != mapColorCount {
		return mapData{}, false
	}
	scale, scaleOK := data["scale"].(int8)
	if (!scaleOK && data["scale"] != nil) || scale < 0 || scale > 4 {
		return mapData{}, false
	}
	if bytes.Equal(colors, blankMapColors[:]) {
		colors = nil
	}
	tracking, trackingOK := nativeMapFlag(data, "trackingPosition", true)
	unlimited, unlimitedOK := nativeMapFlag(data, "unlimitedTracking", false)
	locked, lockedOK := nativeMapFlag(data, "locked", false)
	banners, bannersOK := nativeMapMarkers(data, "banners")
	frames, framesOK := nativeMapMarkers(data, "frames")
	if !trackingOK || !unlimitedOK || !lockedOK || !bannersOK || !framesOK {
		return mapData{}, false
	}
	return mapData{
		dimension: dimension, centerX: x, centerZ: z, scale: int32(scale), colors: colors,
		tracking: tracking, unlimited: unlimited, locked: locked, banners: banners, frames: frames,
	}, true
}

func nativeMapFlag(data map[string]any, key string, defaultValue bool) (bool, bool) {
	value, present := data[key]
	if !present {
		return defaultValue, true
	}
	flag, ok := value.(int8)
	return flag != 0, ok
}

func nativeMapMarkers(data map[string]any, key string) (nbt.List, bool) {
	value, present := data[key]
	if !present {
		return nbt.List{}, true
	}
	list, ok := value.(nbt.List)
	return list, ok && (len(list.Items) == 0 || list.Elem == nbt.TagCompound)
}

func (md mapData) nativePayload() map[string]any {
	colors := md.colors
	if colors == nil {
		colors = blankMapColors[:]
	}
	data := map[string]any{"dimension": md.dimension, "xCenter": md.centerX, "zCenter": md.centerZ, "colors": colors}
	if md.scale != 0 {
		data["scale"] = int8(md.scale)
	}
	if !md.tracking {
		data["trackingPosition"] = int8(0)
	}
	if md.unlimited {
		data["unlimitedTracking"] = int8(1)
	}
	if md.locked {
		data["locked"] = int8(1)
	}
	if len(md.banners.Items) != 0 {
		data["banners"] = md.banners
	}
	if len(md.frames.Items) != 0 {
		data["frames"] = md.frames
	}
	return data
}

type nativeMapSnapshot struct {
	revision    int64
	updateIndex bool
	records     map[int32]mapData
	next        int64
}

func (ms *mapStore) captureNativeSave() nativeMapSnapshot {
	ms.mu.Lock()
	defer ms.mu.Unlock()
	if len(ms.dirty) == 0 {
		return nativeMapSnapshot{}
	}
	return nativeMapSnapshot{records: maps.Clone(ms.dirty), next: ms.next, revision: ms.revision, updateIndex: ms.indexRevision != 0}
}

// A held map can acquire new colors while an earlier save is in flight.
// A successful write acknowledges only the revisions it captured.
func (ms *mapStore) completeNativeSave(through int64) {
	if through == 0 {
		return
	}
	ms.mu.Lock()
	defer ms.mu.Unlock()
	if ms.indexRevision <= through {
		ms.indexRevision = 0
	}
	for id, md := range ms.dirty {
		if md.revision <= through {
			delete(ms.dirty, id)
		}
	}
}

func (snapshot nativeMapSnapshot) write(root string) error {
	if len(snapshot.records) == 0 {
		return nil
	}
	dir := nativeMapDirectory(root)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	for _, id := range slices.Sorted(maps.Keys(snapshot.records)) {
		file := filepath.Join(dir, strconv.FormatInt(int64(id), 10)+".dat")
		if err := writeNativeSavedDataPayload(file, snapshot.records[id].nativePayload()); err != nil {
			return fmt.Errorf("map record %d: %w", id, err)
		}
	}
	if !snapshot.updateIndex {
		return nil
	}
	return writeNativeSavedDataPayload(filepath.Join(dir, nativeMapIndexFile), map[string]any{"map": int32(snapshot.next - 1)})
}
