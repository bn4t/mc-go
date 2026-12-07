package server

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"mc-go/internal/nbt"
)

func nativeBossbarPath(worldDir string) string {
	return filepath.Join(worldDir, "data", "minecraft", "custom_boss_events.dat")
}

func (s *Server) captureNativeBossbars() map[string]any {
	s.bossbarMu.Lock()
	defer s.bossbarMu.Unlock()
	if len(s.bossbars) == 0 && !s.bossbarSavePresent {
		return nil
	}
	s.bossbarSavePresent = true
	data := make(map[string]any, len(s.bossbars))
	for id, b := range s.bossbars {
		data[id] = b.saveNBT()
	}
	return data
}

func (b *bossBar) saveNBT() map[string]any {
	data := map[string]any{"Name": cloneNativeNBT(b.name)}
	if b.visible {
		data["Visible"] = int8(1)
	}
	if b.value != 0 {
		data["Value"] = b.value
	}
	if b.max != 100 {
		data["Max"] = b.max
	}
	if b.color != "white" {
		data["Color"] = b.color
	}
	if b.style != "progress" {
		data["Overlay"] = b.style
	}
	for i, key := range []string{"DarkenScreen", "PlayBossMusic", "CreateWorldFog"} {
		if b.flags&(1<<i) != 0 {
			data[key] = int8(1)
		}
	}
	if len(b.players) != 0 {
		members := slices.Collect(maps.Keys(b.players))
		slices.SortFunc(members, func(a, b [16]byte) int { return bytes.Compare(a[:], b[:]) })
		players := nbt.List{Elem: nbt.TagIntArray}
		for _, id := range members {
			players.Items = append(players.Items, uuidIntArray(id))
		}
		data["Players"] = players
	}
	return data
}

func (s *Server) loadNativeBossbars() error {
	path := nativeBossbarPath(s.WorldDir)
	data, err := readNativeSavedDataPayload(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("load bossbars %s: %w", path, err)
	}

	bars := make(map[string]*bossBar, len(data))
	order := slices.Sorted(maps.Keys(data))
	for _, id := range order {
		row, ok := data[id].(map[string]any)
		if !ok || row["Name"] == nil {
			return fmt.Errorf("load bossbars %s: invalid bar %q", path, id)
		}
		b := &bossBar{
			id: id, name: row["Name"], color: "white", style: "progress",
			max: nbtNumberOr(row["Max"], 100), value: nbtNumberOr(row["Value"], 0),
			visible: nbtTruth(row["Visible"]), uuid: newBossbarUUID(), players: map[[16]byte]bool{},
		}
		if c, ok := row["Color"].(string); ok {
			if _, known := bossBarColors[c]; known {
				b.color = c
			}
		}
		if style, ok := row["Overlay"].(string); ok {
			if _, known := bossBarStyles[style]; known {
				b.style = style
			}
		}
		for i, key := range []string{"DarkenScreen", "PlayBossMusic", "CreateWorldFog"} {
			if nbtTruth(row[key]) {
				b.flags |= 1 << i
			}
		}
		players, _ := row["Players"].(nbt.List)
		for _, raw := range players.Items {
			if ints, ok := raw.([]int32); ok && len(ints) == 4 {
				b.players[uuidFromInts(ints)] = true
			}
		}
		bars[id] = b
	}
	s.bossbarMu.Lock()
	s.bossbars, s.bossbarOrder, s.bossbarSavePresent = bars, order, true
	s.bossbarMu.Unlock()
	return nil
}

func writeNativeBossbars(worldDir string, data map[string]any) error {
	if data == nil {
		return nil
	}
	path := nativeBossbarPath(worldDir)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return writeNativeSavedDataPayload(path, data)
}
