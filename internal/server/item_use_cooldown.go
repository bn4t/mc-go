package server

import (
	"fmt"
	"math"
	"strings"

	"mc-go/internal/protocol"
	"mc-go/internal/world"
)

const compUseCooldown = 26

// UseCooldownPatch holds deviations from an item's use_cooldown component.
// A positive duration, however short, can still produce a zero-tick packet.
// An empty group means that the item's own identifier is the group key.
type UseCooldownPatch struct {
	Seconds float32 `json:"seconds,omitempty"`
	Group   string  `json:"cooldown_group,omitempty"`
	Removed bool    `json:"removed,omitempty"`
}

func (it *ItemStack) normalizeUseCooldown() {
	p := it.UseCooldown
	if p == (UseCooldownPatch{}) {
		return
	}
	name, _ := world.ItemName(it.ID)
	ticks := defaultUseCooldownTicks[name]
	if p.Removed && ticks == 0 || !p.Removed && p.Group == "" && p.Seconds == float32(ticks)/20 {
		it.UseCooldown = UseCooldownPatch{}
	}
}

func (it ItemStack) cooldownGroup(name string) string {
	if group := it.UseCooldown.Group; group != "" {
		return group
	}
	return name
}

func (it ItemStack) cooldownTicks(name string) (int32, bool) {
	p := it.UseCooldown
	if p.Removed {
		return 0, false
	}
	if p.Seconds > 0 {
		ticks := p.Seconds * 20
		if ticks >= math.MaxInt32 {
			return math.MaxInt32, true
		}
		return int32(ticks), true
	}
	ticks := defaultUseCooldownTicks[name]
	return ticks, ticks > 0
}

func (s *Server) applyUseCooldown(sess *Session, st ItemStack, name string) {
	if ticks, ok := st.cooldownTicks(name); ok {
		s.addCooldown(sess, st.cooldownGroup(name), ticks)
	}
}

func (cd UseCooldownPatch) addToComponents(comps map[string]any) {
	if cd.Removed {
		comps["!minecraft:use_cooldown"] = map[string]any{}
	} else if cd.Seconds > 0 {
		value := map[string]any{"seconds": cd.Seconds}
		if cd.Group != "" {
			value["cooldown_group"] = cd.Group
		}
		comps["minecraft:use_cooldown"] = value
	}
}

func (p UseCooldownPatch) write(b *protocol.Buffer) {
	b.Float(p.Seconds)
	b.Bool(p.Group != "")
	if p.Group != "" {
		b.String(p.Group)
	}
}

func readUseCooldown(r *protocol.PacketReader) (UseCooldownPatch, error) {
	seconds, err := r.Float()
	if err != nil {
		return UseCooldownPatch{}, err
	}
	if !(seconds > 0) || math.IsInf(float64(seconds), 0) {
		return UseCooldownPatch{}, fmt.Errorf("slot: invalid cooldown duration %g", seconds)
	}
	p := UseCooldownPatch{Seconds: seconds}
	present, err := slotBool(r)
	if err != nil || !present {
		return p, err
	}
	raw, err := r.String()
	if err != nil {
		return UseCooldownPatch{}, err
	}
	if !validJavaIdentifier(raw) {
		return UseCooldownPatch{}, fmt.Errorf("slot: invalid cooldown group %q", raw)
	}
	p.Group = componentResourceID(raw)
	return p, nil
}

func (it *ItemStack) setUseCooldown(tag *snbtTag) string {
	obj, ok := snbtToValue(tag).(map[string]any)
	if !ok {
		return "Not a map: " + snbtCanon(tag)
	}
	var problems []string
	cd := UseCooldownPatch{}
	if raw, ok := obj["cooldown_group"]; ok {
		if err := componentIdentifierFailure(raw); err != "" {
			problems = append(problems, err)
		} else {
			cd.Group = componentResourceID(raw.(string))
		}
	}
	if raw, ok := obj["seconds"]; !ok {
		problems = append(problems, "No key seconds in MapLike["+snbtCanon(tag)+"]")
	} else if seconds, number := nbtFloat(raw); !number {
		problems = append(problems, "Not a number")
	} else if !(seconds > 0) || math.IsInf(float64(seconds), 0) {
		problems = append(problems, "Value must be positive: "+javaFloatStr32(seconds))
	} else {
		cd.Seconds = seconds
	}
	if len(problems) > 0 {
		return strings.Join(problems, "; ")
	}
	it.UseCooldown = cd
	return ""
}
