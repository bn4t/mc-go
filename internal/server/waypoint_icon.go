package server

import (
	"math"
	"strconv"
	"strings"
)

// A locator icon records only explicit overrides. The team fallback is
// resolved for each connection and never enters the entity's save data.
// Hex input carries an opaque alpha byte. Named colors keep just the RGB
// value, even when both choices produce the same three bytes on the wire.
type waypointIcon struct {
	Style    string `json:"style,omitempty"`
	Color    int32  `json:"color,omitempty"`
	HasColor bool   `json:"has_color,omitempty"`
}

const defaultWaypointStyle = "minecraft:default"

func (icon waypointIcon) style() string {
	if icon.Style == "" {
		return defaultWaypointStyle
	}
	return icon.Style
}

func (icon *waypointIcon) setStyle(style string) {
	if style == defaultWaypointStyle {
		style = ""
	}
	icon.Style = style
}

func (icon *waypointIcon) setColor(value string) {
	if digits, ok := strings.CutPrefix(value, "#"); ok {
		// The command parser expands shorthand and validates all six digits.
		rgb, _ := strconv.ParseUint(digits, 16, 24)
		icon.Color, icon.HasColor = int32(rgb)|(-1<<24), true
		return
	}
	icon.Color, icon.HasColor = wpNamedColors[value]
}

func (icon waypointIcon) saveTo(m map[string]any) {
	if !icon.HasColor && icon.style() == defaultWaypointStyle {
		return
	}
	entry := map[string]any{"style": icon.style()}
	if icon.HasColor {
		entry["color"] = icon.Color
	}
	m["locator_bar_icon"] = entry
}

func readWaypointIcon(value any) waypointIcon {
	entry, _ := value.(map[string]any)
	raw, ok := entry["style"].(string)
	if !ok {
		return waypointIcon{}
	}
	style, ok := reslocID(raw)
	if !ok {
		return waypointIcon{}
	}
	if strings.HasPrefix(style, ":") {
		style = "minecraft" + style
	}
	var icon waypointIcon
	icon.setStyle(style)
	icon.Color, icon.HasColor = waypointSavedColor(entry["color"])
	return icon
}

func waypointSavedColor(value any) (int32, bool) {
	if n, ok := nbtCodecInt(value); ok {
		return n, true
	}
	// The alternate vector input takes the low byte of each scaled,
	// floored component. Values outside [0,1] can wrap.
	channels, ok := nbtNumericTriple(value)
	if !ok {
		return 0, false
	}
	color := int32(255)
	for _, value := range channels {
		channel := nbtFloatInt(math.Floor(float64(float32(value) * 255)))
		color = color<<8 | int32(byte(channel))
	}
	return color, true
}

// Player icons survive body replacement. Other living entities carry
// their own override for as long as they exist.
func (e *Entity) waypointIcon() *waypointIcon {
	if e.javaPlayer != nil {
		return &e.javaPlayer.wpIcon
	}
	return &e.wpIcon
}
