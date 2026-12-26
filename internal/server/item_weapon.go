package server

import (
	"math"
	"strconv"
	"strings"

	"mc-go/internal/protocol"
	"mc-go/internal/world"
)

const compWeapon = 29

type weaponSpec struct {
	Damage         int32   `json:"item_damage_per_attack"`
	DisableSeconds float32 `json:"disable_blocking_for_seconds,omitempty"`
}

// A zero wear cost is still a weapon. Distinguish the component
// override from both an inherited value and an explicit removal.
type WeaponPatch struct {
	weaponSpec
	Set     bool `json:"set,omitempty"`
	Removed bool `json:"removed,omitempty"`
}

func (it ItemStack) weapon(name string) (weaponSpec, bool) {
	switch {
	case it.Weapon.Removed:
		return weaponSpec{}, false
	case it.Weapon.Set:
		return it.Weapon.weaponSpec, true
	default:
		w, ok := itemWeapons[name]
		return w, ok
	}
}

func (it *ItemStack) normalizeWeapon() {
	p := it.Weapon
	if !p.Set && !p.Removed {
		return
	}
	name, _ := world.ItemName(it.ID)
	base, has := itemWeapons[name]
	if (p.Removed && !has) || (p.Set && has && p.Damage == base.Damage && math.Float32bits(p.DisableSeconds) == math.Float32bits(base.DisableSeconds)) {
		it.Weapon = WeaponPatch{}
		it.rememberPatchOrder(strings.ReplaceAll(it.patchOrder, string(rune(compWeapon)), ""))
	}
}

func (w weaponSpec) write(b *protocol.Buffer) {
	b.VarInt(w.Damage)
	b.Float(w.DisableSeconds)
}

func readWeapon(r *protocol.PacketReader) (WeaponPatch, error) {
	n, err := r.VarInt()
	if err != nil {
		return WeaponPatch{}, err
	}
	d, err := r.Float()
	if err != nil {
		return WeaponPatch{}, err
	}
	if n < 0 || math.Signbit(float64(d)) || math.IsNaN(float64(d)) || math.IsInf(float64(d), 0) {
		return WeaponPatch{}, &componentFailure{codec: true}
	}
	return WeaponPatch{weaponSpec: weaponSpec{Damage: n, DisableSeconds: d}, Set: true}, nil
}

func (w weaponSpec) value() map[string]any {
	out := map[string]any{}
	if w.Damage != 1 {
		out["item_damage_per_attack"] = w.Damage
	}
	if math.Float32bits(w.DisableSeconds) != 0 {
		out["disable_blocking_for_seconds"] = w.DisableSeconds
	}
	return out
}

func (it *ItemStack) setWeapon(tag *snbtTag) string {
	obj, ok := snbtToValue(tag).(map[string]any)
	if !ok {
		return "Not a map: " + snbtCanon(tag)
	}
	w := weaponSpec{Damage: 1}
	var errors []string
	if raw, ok := obj["disable_blocking_for_seconds"]; ok {
		if seconds, number := nbtFloat(raw); !number {
			errors = append(errors, "Not a number")
		} else if !(seconds >= 0) || math.IsInf(float64(seconds), 0) {
			errors = append(errors, "Value must be non-negative: "+javaFloatStr32(seconds))
		} else if seconds != 0 {
			w.DisableSeconds = seconds
		}
	}
	if raw, ok := obj["item_damage_per_attack"]; ok {
		if n, number := nbtCodecInt(raw); !number {
			errors = append(errors, "Not a number")
		} else if n < 0 {
			errors = append(errors, "Value must be non-negative: "+strconv.FormatInt(int64(n), 10))
		} else {
			w.Damage = n
		}
	}
	if len(errors) > 0 {
		return strings.Join(errors, "; ")
	}
	it.Weapon = WeaponPatch{weaponSpec: w, Set: true}
	return ""
}

func (p WeaponPatch) addToComponents(m map[string]any) {
	if p.Removed {
		m["!minecraft:weapon"] = map[string]any{}
	} else if p.Set {
		m["minecraft:weapon"] = p.value()
	}
}
