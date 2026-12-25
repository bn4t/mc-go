package server

import "mc-go/internal/nbt"

// A literal typed by a player stays a string even when it looks like
// component syntax. The flags only mark structured components received
// as such. Both forms store immutable strings for detached snapshots.
type signLineTypes struct {
	Original [4]bool `json:"original,omitzero"`
	Filtered [4]bool `json:"filtered,omitzero"`
}

type signLines struct {
	text       [4]string
	structured [4]bool
}

func (s signSideStyled) selected(filter bool) signLines {
	if filter && s.filtered != nil {
		return signLines{*s.filtered, s.types.Filtered}
	}
	return signLines{s.lines, s.types.Original}
}

func signLinesFromNBT(v any) (signLines, bool) {
	var out signLines
	list, ok := v.(nbt.List)
	if !ok || len(list.Items) != len(out.text) {
		return out, false
	}
	for i, m := range list.Items {
		switch line := normalizedComponentNBT(nbtListItem(m)).(type) {
		case string:
			out.text[i] = line
		case map[string]any:
			out.text[i] = componentSNBT(line)
			out.structured[i] = true
		default:
			return signLines{}, false
		}
	}
	return out, true
}

func (lines signLines) nbt() nbt.List {
	items := make([]any, 4)
	for i, text := range lines.text {
		items[i] = componentNBTValue(text, lines.structured[i])
	}
	return snbtListValue(items)
}

// Ink cares about the rendered text including siblings. Editing checks
// only the root of every line, even when a translation renders as empty.
func signSideHasText(s signSideStyled, filtered bool) bool {
	lines := s.selected(filtered)
	for i, text := range lines.text {
		if componentFromStored(text, lines.structured[i]).plain() != "" {
			return true
		}
	}
	return false
}

func (lines signLines) editable() bool {
	for i, structured := range lines.structured {
		if !structured {
			continue
		}
		value, _ := componentNBTValue(lines.text[i], true).(map[string]any)
		if _, literal := value["text"].(string); !literal {
			return false
		}
	}
	return true
}

// An accepted submission replaces the contents and siblings but
// carries each selected line's style to its new literal.
func (side signSideStyled) edited(text [4]string, filtered bool) signSideStyled {
	previous := side.selected(filtered)
	next := signSideStyled{lines: text, color: side.color, glowing: side.glowing}
	for i, structured := range previous.structured {
		if !structured {
			continue
		}
		old := componentFromStored(previous.text[i], true)
		line := component{text: text[i], color: old.color, font: old.font, insertion: old.insertion, style: old.style, hover: old.hover, clickEvent: old.clickEvent}
		if !line.isPlain() {
			next.lines[i] = componentSNBT(line.nested())
			next.types.Original[i] = true
		}
	}
	return next
}
