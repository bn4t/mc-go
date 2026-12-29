package server

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"mc-go/internal/nbt"
)

func nativeScoreboardPath(worldDir string) string {
	return filepath.Join(worldDir, "data", "minecraft", "scoreboard.dat")
}

func (s *Server) captureNativeScoreboard() map[string]any {
	b := &s.board
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.nativeOther == nil {
		if len(b.objectives) == 0 && len(b.teams) == 0 {
			return nil
		}
		// Remember that a later save must also write removals.
		b.nativeOther = map[string]any{}
	}
	payload := cloneNativeNBT(b.nativeOther).(map[string]any)

	var objectives, scores []any
	for _, name := range slices.Sorted(maps.Keys(b.objectives)) {
		objectives = append(objectives, b.objectives[name].saveNBT(name))
	}
	for _, holder := range b.holderOrder {
		for _, objective := range b.scoreOrder[holder] {
			scores = append(scores, b.scores[holder][objective].saveNBT(holder, objective))
		}
	}
	slots := map[string]any{}
	for slot, objective := range b.displaySlots {
		if name := nativeScoreboardSlotName(slot); name != "" && objective != "" {
			slots[name] = objective
		}
	}
	if len(objectives) != 0 {
		payload["Objectives"] = nbt.List{Elem: nbt.TagCompound, Items: objectives}
	}
	if len(scores) != 0 {
		payload["PlayerScores"] = nbt.List{Elem: nbt.TagCompound, Items: scores}
	}
	if len(slots) != 0 {
		payload["DisplaySlots"] = slots
	}
	if len(b.teams) != 0 {
		teams := nbt.List{Elem: nbt.TagCompound}
		for _, name := range b.orderedTeamsLocked() {
			teams.Items = append(teams.Items, b.teams[name].saveNBT())
		}
		payload["Teams"] = teams
	}
	return payload
}

func (o *sbObjective) saveNBT(name string) map[string]any {
	display := o.display
	if display == nil {
		display = name
	}
	row := map[string]any{"Name": name, "DisplayName": cloneNativeNBT(display)}
	if o.criteria != "dummy" {
		row["CriteriaName"] = o.criteria
	}
	if o.renderType == 1 {
		row["RenderType"] = "hearts"
	}
	if o.autoUpdate {
		row["display_auto_update"] = int8(1)
	}
	if format := o.numberFormat.saveNBT(); format != nil {
		row["format"] = format
	}
	return row
}

func (e *sbScore) saveNBT(holder, objective string) map[string]any {
	row := map[string]any{"Name": holder, "Objective": objective}
	if e.value != 0 {
		row["Score"] = e.value
	}
	if e.locked {
		row["Locked"] = int8(1)
	}
	if e.display != nil {
		row["display"] = cloneNativeNBT(e.display)
	}
	if format := e.format.saveNBT(); format != nil {
		row["format"] = format
	}
	return row
}

func (f *sbNumberFormat) saveNBT() map[string]any {
	if f == nil {
		return nil
	}
	switch f.kind {
	case 0:
		return map[string]any{"type": "minecraft:blank"}
	case 1:
		style, _ := f.style.(map[string]any)
		data := cloneNativeNBT(style).(map[string]any)
		data["type"] = "minecraft:styled"
		return data
	case 2:
		return map[string]any{"type": "minecraft:fixed", "value": cloneNativeNBT(f.fixed)}
	}
	return nil
}

func nativeScoreNumberFormat(value any) *sbNumberFormat {
	data, _ := value.(map[string]any)
	switch data["type"] {
	case "minecraft:blank", "blank":
		return &sbNumberFormat{kind: 0}
	case "minecraft:styled", "styled":
		style := maps.Clone(data)
		delete(style, "type")
		return &sbNumberFormat{kind: 1, style: style}
	case "minecraft:fixed", "fixed":
		return &sbNumberFormat{kind: 2, fixed: data["value"]}
	}
	return nil
}

func nativeScoreboardSlotName(slot int) string {
	switch slot {
	case 0:
		return "list"
	case 1:
		return "sidebar"
	case 2:
		return "below_name"
	}
	if slot >= 3 && slot-3 < len(vanillaTeamColors) {
		return "sidebar.team." + vanillaTeamColors[slot-3]
	}
	return ""
}

func (s *Server) loadNativeScoreboard() error {
	path := nativeScoreboardPath(s.WorldDir)
	data, err := readNativeSavedDataPayload(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("load scoreboard %s: %w", path, err)
	}
	objectives, err := nativeScoreboardRows(data, "Objectives")
	if err != nil {
		return fmt.Errorf("load scoreboard %s: %w", path, err)
	}
	scores, err := nativeScoreboardRows(data, "PlayerScores")
	if err != nil {
		return fmt.Errorf("load scoreboard %s: %w", path, err)
	}
	teams, err := nativeScoreboardRows(data, "Teams")
	if err != nil {
		return fmt.Errorf("load scoreboard %s: %w", path, err)
	}
	slots, ok := data["DisplaySlots"].(map[string]any)
	if data["DisplaySlots"] != nil && !ok {
		return fmt.Errorf("load scoreboard %s: invalid DisplaySlots", path)
	}

	b := &s.board
	b.mu.Lock()
	defer b.mu.Unlock()
	b.objectives = map[string]*sbObjective{}
	for _, row := range objectives {
		name, _ := row["Name"].(string)
		if name == "" {
			continue
		}
		criteria, _ := row["CriteriaName"].(string)
		if criteria == "" {
			criteria = "dummy"
		}
		o := &sbObjective{
			criteria: criteria, display: row["DisplayName"],
			autoUpdate: nbtTruth(row["display_auto_update"]), numberFormat: nativeScoreNumberFormat(row["format"]),
		}
		if row["RenderType"] == "hearts" {
			o.renderType = 1
		}
		b.objectives[name] = o
	}
	b.syncObjectiveIndexLocked()

	b.scores, b.scoreOrder, b.holderOrder = nil, nil, nil
	for _, row := range scores {
		name, _ := row["Name"].(string)
		objective, _ := row["Objective"].(string)
		if name == "" || b.objectives[objective] == nil {
			continue
		}
		value, _ := nbtInt32(row["Score"])
		s.setScoreLocked(name, objective, value)
		e := b.scores[name][objective]
		e.locked = nbtTruth(row["Locked"])
		e.display = row["display"]
		e.format = nativeScoreNumberFormat(row["format"])
	}

	b.displaySlots = map[int]string{}
	for name, raw := range slots {
		objective, _ := raw.(string)
		if slot, ok := scoreboardSlotID(name); ok && b.objectives[objective] != nil {
			b.displaySlots[slot] = objective
		}
	}
	b.teams = map[string]*team{}
	for _, row := range teams {
		t := teamFromNBT(row)
		if t.name != "" {
			b.teams[t.name] = t
		}
	}
	// Keep loaded SavedData fields outside the modeled board.
	b.nativeOther = data
	delete(b.nativeOther, "Teams")
	delete(b.nativeOther, "Objectives")
	delete(b.nativeOther, "PlayerScores")
	delete(b.nativeOther, "DisplaySlots")
	return nil
}

func nativeScoreboardRows(data map[string]any, name string) ([]map[string]any, error) {
	raw, exists := data[name]
	if !exists {
		return nil, nil
	}
	list, ok := raw.(nbt.List)
	if !ok {
		return nil, fmt.Errorf("invalid %s", name)
	}
	rows := make([]map[string]any, 0, len(list.Items))
	for _, item := range list.Items {
		row, ok := item.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("invalid entry in %s", name)
		}
		rows = append(rows, row)
	}
	return rows, nil
}

func writeNativeScoreboard(worldDir string, data map[string]any) error {
	if data == nil {
		return nil
	}
	path := nativeScoreboardPath(worldDir)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return writeNativeSavedDataPayload(path, data)
}
