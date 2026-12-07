package server

// wardenWarningTracker is the player's persisted warning and cooldown state.
type wardenWarningTracker struct {
	TicksSinceLastWarning int32 `json:"ticks_since_last_warning"`
	WarningLevel          int32 `json:"warning_level"`
	CooldownTicks         int32 `json:"cooldown_ticks"`
}

func (w *wardenWarningTracker) tick() {
	if w.TicksSinceLastWarning >= 12000 {
		w.TicksSinceLastWarning = 0
		w.WarningLevel = max(0, w.WarningLevel-1)
	} else {
		w.TicksSinceLastWarning++
	}
	if w.CooldownTicks > 0 {
		w.CooldownTicks--
	}
}

func (w wardenWarningTracker) saveNBT() map[string]any {
	return map[string]any{
		"ticks_since_last_warning": w.TicksSinceLastWarning,
		"warning_level":            w.WarningLevel,
		"cooldown_ticks":           w.CooldownTicks,
	}
}

func wardenWarningFromNBT(value any) wardenWarningTracker {
	root, _ := value.(map[string]any)
	var tracker wardenWarningTracker
	for key, field := range map[string]*int32{
		"ticks_since_last_warning": &tracker.TicksSinceLastWarning,
		"warning_level":            &tracker.WarningLevel,
		"cooldown_ticks":           &tracker.CooldownTicks,
	} {
		raw, present := root[key]
		if !present {
			continue
		}
		number, ok := nbtInt32(raw)
		if !ok || number < 0 {
			return wardenWarningTracker{}
		}
		*field = number
	}
	return tracker
}
