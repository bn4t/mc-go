package server

import (
	"bytes"
	"fmt"
	"math"
	"strconv"
	"strings"

	"mc-go/internal/nbt"
)

// component is a chat component in the shape vanilla's built-in
// commands produce: a plain literal, or a translation key with typed
// arguments. Vanilla words its command replies as translatable
// components so the client renders them in its own language, and each
// argument keeps its own NBT type - a game time is a long, a timeline
// name is a string, a timeline value is a compound - so the wire form
// is reproduced field for field rather than flattened to text.
type component struct {
	// text is a literal component's text. A component with a translate
	// key carries no text of its own.
	text string
	// translate is the translation key, e.g.
	// "commands.time.query.gametime". Presence is tracked separately
	// because an empty key can still have a fallback and arguments.
	translate        string
	translatePresent bool
	// fallback and keybind retain their presence, including empty strings.
	// On a dedicated server, an unresolved keybind renders as its ID.
	fallback *string
	keybind  *string
	// An unresolved selector renders as its source pattern. Its optional
	// separator remains a component when the name is serialized.
	selector  *string
	separator any
	// Unresolved score and NBT contents render no text on the server, but
	// their typed fields must survive when a display name is serialized.
	unresolvedContent map[string]any
	// with holds the translation arguments: string, int32, int64,
	// float32, float64, a nestedCompound, or a whole component (an
	// /item reply passes the target name and the item brackets as
	// compounds among numbers).
	with []any
	// color styles the component, "red" for command errors.
	color string
	// font retains an explicit font identifier on parsed components.
	font *string
	// Explicit formatting flags distinguish false from an absent style.
	style componentStyle
	// commandFailure is semantic command feedback, independent of styling.
	// It is never serialized into the text component.
	commandFailure bool
	// extra holds sibling components; vanilla puts a command's message
	// in extra when it also carries a style.
	extra []component
	// emptyKey is a literal rendered under the empty entry name vanilla
	// uses inside command context messages, {"": "tick "}. Such a
	// component carries no text field of its own. forceCompound keeps
	// an empty emptyKey a compound — /data's pretty SNBT prints {"": ""}
	// spacers that would otherwise collapse to a bare string inside a
	// compound-typed extra list.
	emptyKey      string
	forceCompound bool
	// underlined and italic are the style flags vanilla sets on the
	// token a failed parse points at, and on the cursor marker.
	underlined bool
	italic     bool
	bold       bool
	// click is the input of a suggest_command click event, which is how
	// vanilla makes a failed command clickable in the client.
	click string
	// copyTo carries a copy_to_clipboard click event — /seed's bracketed
	// seed copies itself on click.
	copyTo string
	// runCmd carries a run_command click event — /fetchprofile's bracketed
	// give-item and summon actions run themselves on click.
	runCmd string
	// clickEvent retains an existing component's typed click event.
	clickEvent map[string]any
	// insertion is the shift-click insertion text, which vanilla sets on
	// the entity names its replies carry (/item names its target).
	insertion string
	// hover is a hover_event compound, e.g. show_entity on an /item
	// target or show_item on the item its brackets name.
	hover map[string]any
}

type componentStyle struct {
	bold, italic, underlined, strikethrough, obfuscated *bool
	shadowColor                                         *int32
}

func componentStyleBool(v any) *bool {
	if value, ok := v.(int8); ok {
		flag := value != 0
		return &flag
	}
	return nil
}

func (s componentStyle) writeNBT(m map[string]any) {
	if s.shadowColor != nil {
		m["shadow_color"] = *s.shadowColor
	}
	for _, flag := range []struct {
		name  string
		value *bool
	}{
		{"bold", s.bold}, {"italic", s.italic}, {"underlined", s.underlined},
		{"strikethrough", s.strikethrough}, {"obfuscated", s.obfuscated},
	} {
		if flag.value != nil {
			value := int8(0)
			if *flag.value {
				value = 1
			}
			m[flag.name] = value
		}
	}
}

// nestedCompound is an NBT compound used as a translation argument.
// Vanilla passes resource keys and numbers this way: /time set reports
// {"" -> "minecraft:overworld"} and {"" -> 5000}, an entry with an
// empty name.
type nestedCompound struct {
	key   string
	value any
}

// literal builds a plain-text component.
func literal(text string) component { return component{text: text} }

// plain renders the component to flat text the way vanilla's sinks do
// for non-NBT output (RCON replies, log lines): literals concatenate,
// translate keys resolve through langEnUS, and style fields drop.
func (c component) plain() string {
	var b strings.Builder
	c.writePlain(&b)
	return b.String()
}

func (c component) hasTranslation() bool {
	return c.translatePresent || c.translate != ""
}

func (c component) writePlain(b *strings.Builder) {
	switch {
	case c.hasTranslation():
		b.WriteString(translatePlainWithFallback(c.translate, c.fallback, c.with))
	case c.keybind != nil:
		b.WriteString(*c.keybind)
	case c.selector != nil:
		b.WriteString(*c.selector)
	case c.unresolvedContent != nil:
	case c.emptyKey != "":
		plainArg(b, c.emptyKey)
	default:
		b.WriteString(c.text)
	}
	for i := range c.extra {
		c.extra[i].writePlain(b)
	}
}

// plainArg writes a translation argument's flat form: components render
// recursively, nestedCompound renders its value, scalars go verbatim.
func plainArg(b *strings.Builder, v any) {
	switch v := v.(type) {
	case component:
		v.writePlain(b)
	case *component:
		v.writePlain(b)
	case nestedCompound:
		plainArg(b, v.value)
	case map[string]any:
		if k, ok := v["translate"].(string); ok {
			b.WriteString(translatePlain(k, nil))
		}
	case string:
		b.WriteString(v)
	case float32:
		writePlainFloat(b, float64(v), 32)
	case float64:
		writePlainFloat(b, v, 64)
	case nil:
	default:
		fmt.Fprint(b, v)
	}
}

func writePlainFloat(b *strings.Builder, v float64, bits int) {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		fmt.Fprint(b, v)
		return
	}
	b.WriteString(snbtJavaFloat(v, bits))
}

// translatePlain resolves a translation key to English and substitutes
// its arguments the way vanilla's flat rendering does: "%s" consumes
// the next argument, "%N$s" an indexed one, "%%" a literal percent. An
// unknown key is used as the pattern if there is no fallback. A format
// error leaves the whole pattern unexpanded.
func translatePlain(key string, with []any) string {
	return translatePlainWithFallback(key, nil, with)
}

func translatePlainWithFallback(key string, fallback *string, with []any) string {
	// Spawn feedback uses legacy wire keys with the extended argument lists.
	if key == "commands.setworldspawn.success" && len(with) == 6 ||
		(key == "commands.spawnpoint.success.single" || key == "commands.spawnpoint.success.multiple") && len(with) == 7 {
		key += ".new"
	}
	pat, ok := langEnUS[key]
	if !ok {
		if fallback == nil {
			pat = key
		} else {
			pat = *fallback
		}
	}
	var b strings.Builder
	next := 0
	for i := 0; i < len(pat); i++ {
		if pat[i] != '%' {
			b.WriteByte(pat[i])
			continue
		}
		if i+1 >= len(pat) {
			return pat
		}
		j := i + 1
		// "%N$s" — digits then $ then s
		k := j
		for k < len(pat) && pat[k] >= '0' && pat[k] <= '9' {
			k++
		}
		if k > j && k+1 < len(pat) && pat[k] == '$' && pat[k+1] == 's' {
			idx, err := strconv.ParseInt(pat[j:k], 10, 32)
			if err != nil || idx == 0 || idx > int64(len(with)) {
				return pat
			}
			plainArg(&b, with[idx-1])
			i = k + 1
			continue
		}
		switch pat[j] {
		case '%':
			b.WriteByte('%')
			i = j
		case 's':
			if next >= len(with) {
				return pat
			}
			plainArg(&b, with[next])
			next++
			i = j
		default:
			return pat
		}
	}
	return b.String()
}

// translatable builds a translation component, vanilla's
// Component.translatable.
func translatable(key string, with ...any) component {
	return component{translate: key, translatePresent: true, with: with}
}

// commandError builds the component vanilla replies with when a command
// fails: an empty red literal carrying the message as its extra.
func commandError(key string, with ...any) component {
	return component{
		color: "red", commandFailure: true,
		extra: []component{translatable(key, with...)}, text: "",
	}
}

// isPlain reports whether the component is a bare literal, which
// vanilla sends as a string rather than a compound.
func (c component) isPlain() bool {
	return !c.hasTranslation() && c.keybind == nil && c.selector == nil && c.unresolvedContent == nil && c.color == "" && c.font == nil && len(c.extra) == 0 &&
		c.emptyKey == "" && !c.forceCompound && c.click == "" && c.copyTo == "" &&
		c.runCmd == "" && len(c.clickEvent) == 0 && c.style == (componentStyle{}) &&
		c.insertion == "" && len(c.hover) == 0 && !c.underlined && !c.italic && !c.bold
}

// nested renders the component as an NBT compound.
func (c component) nested() map[string]any {
	m := map[string]any{}
	if len(c.clickEvent) > 0 {
		m["click_event"] = c.clickEvent
	}
	if c.click != "" {
		m["click_event"] = map[string]any{
			"action":  "suggest_command",
			"command": c.click,
		}
	}
	if c.copyTo != "" {
		m["click_event"] = map[string]any{
			"action": "copy_to_clipboard",
			"value":  c.copyTo,
		}
	}
	if c.runCmd != "" {
		m["click_event"] = map[string]any{
			"action":  "run_command",
			"command": c.runCmd,
		}
	}
	if c.color != "" {
		m["color"] = c.color
	}
	if c.font != nil {
		m["font"] = *c.font
	}
	c.style.writeNBT(m)
	if len(c.extra) > 0 {
		m["extra"] = componentsNBT(c.extra)
	}
	if c.italic {
		m["italic"] = int8(1)
	}
	if c.bold {
		m["bold"] = int8(1)
	}
	if c.insertion != "" {
		m["insertion"] = c.insertion
	}
	if len(c.hover) > 0 {
		m["hover_event"] = c.hover
	}
	if c.hasTranslation() {
		m["translate"] = c.translate
		if c.fallback != nil {
			m["fallback"] = *c.fallback
		}
	} else if c.keybind != nil {
		m["keybind"] = *c.keybind
	} else if c.selector != nil {
		m["selector"] = *c.selector
		if c.separator != nil {
			m["separator"] = c.separator
		}
	} else if c.unresolvedContent != nil {
		for key, value := range c.unresolvedContent {
			m[key] = value
		}
	}
	// The content forms are exclusive: a translation carries no text
	// field at all - not even an empty one, which the real server
	// leaves out - an empty-keyed literal puts its text under "", a
	// bare literal (no other fields) does the same, and a literal
	// carrying any other field spells its text under "text".
	switch {
	case c.hasTranslation() || c.keybind != nil || c.selector != nil || c.unresolvedContent != nil:
	case c.emptyKey != "" || c.forceCompound:
		m[""] = c.emptyKey
	case len(m) == 0:
		// A bare PlainTextContents literal serializes its text under
		// the empty entry name — vanilla's {"": "Server"} — while any
		// other field (style, click, extra) keeps the named "text".
		m[""] = c.text
	default:
		m["text"] = c.text
	}
	if c.underlined {
		m["underlined"] = int8(1)
	}
	if len(c.with) > 0 {
		l, err := argumentList(c.with)
		if err == nil {
			m["with"] = l
		}
	}
	return m
}

// errorContext is the second message vanilla sends after a failed
// parse. It repeats the input as a gray, clickable component with the
// token the parse stopped on marked in red, and ends at the cursor the
// real server reports: the start of the token it failed on, or the end
// of the last one it consumed.
//
// The shape was read off the real server byte for byte, including the
// parts that look arbitrary: the input is echoed in ten-character
// windows around the cursor with "..." when it was clipped, empty
// pieces are left out rather than sent blank, and the click event
// suggests the whole input as "/<input>".
func errorContext(input string, cursor int) component {
	if cursor < 0 {
		cursor = 0
	}
	if cursor > len(input) {
		cursor = len(input)
	}
	var items []component
	// The parser measures byte offsets. The context includes the
	// preceding ten Java UTF-16 code units, including supplementary
	// characters and a possible cut between surrogate halves.
	units := nbt.UTF16Units(input[:cursor])
	if len(units) > 10 {
		items = append(items, component{emptyKey: "..."})
		units = units[len(units)-10:]
	}
	if prefix := nbt.StringFromUTF16(units); prefix != "" {
		items = append(items, component{emptyKey: prefix})
	}
	if tail := input[cursor:]; tail != "" {
		items = append(items, component{color: "red", underlined: true, text: tail})
	}
	items = append(items, component{color: "red", italic: true, translate: "command.context.here"})
	return component{
		color: "red",
		extra: []component{{
			click: "/" + input,
			color: "gray",
			extra: items,
			text:  "",
		}},
		text: "",
	}
}

// menuTitle encodes an Open Screen title the way vanilla 26.2 does: a
// compound holding only the menu's translation key, e.g.
// {"translate": "container.chest"} for an unnamed chest. Measured
// across every menu (see TestContainerOpenParity): the real server
// never sends the literal English name for an unrenamed container.
func menuTitle(key string) []byte {
	return translatable(key).content()
}

func namedMenuTitle(key string, name any) []byte {
	if name != nil {
		var encoded bytes.Buffer
		if err := nbt.WriteUnnamed(&encoded, name); err == nil {
			return encoded.Bytes()
		}
	}
	return menuTitle(key)
}

// content encodes the component as the payload of a System Chat packet.
// A plain literal stays a TAG_String root, the compact form vanilla
// also uses for unstyled text.
func (c component) content() []byte {
	var buf bytes.Buffer
	if err := c.writeContent(&buf); err != nil {
		return textComponentContent(c.text)
	}
	return buf.Bytes()
}

func (c component) writeContent(buf *bytes.Buffer) error {
	if c.isPlain() {
		return nbt.WriteUnnamed(buf, c.text)
	}
	return nbt.WriteUnnamed(buf, c.nested())
}

// componentsNBT renders a list of components as its NBT list tag.
// Vanilla decides the element type per list: an all-literal list is a
// String list, but a compound anywhere makes every element a compound —
// a bare literal then takes its empty-key form {"": text}.
func componentsNBT(cs []component) nbt.List {
	// An unstyled empty-key piece is a literal like a plain one: a list
	// of only literals is a String list ({"extra":["{","}"]}), and in a
	// compound list each renders {"": text}.
	stringable := func(c component) bool {
		if c.isPlain() {
			return true
		}
		return c.emptyKey != "" && !c.forceCompound && c.color == "" && c.font == nil &&
			len(c.extra) == 0 && c.click == "" && c.copyTo == "" && c.runCmd == "" && len(c.clickEvent) == 0 && c.insertion == "" &&
			len(c.hover) == 0 && !c.hasTranslation() && c.keybind == nil && c.selector == nil && c.unresolvedContent == nil && c.style == (componentStyle{}) && !c.underlined && !c.italic && !c.bold
	}
	compound := false
	for _, c := range cs {
		if !stringable(c) {
			compound = true
			break
		}
	}
	items := make([]any, 0, len(cs))
	for _, c := range cs {
		if stringable(c) {
			text := c.text
			if c.emptyKey != "" {
				text = c.emptyKey
			}
			if compound {
				items = append(items, map[string]any{"": text})
			} else {
				items = append(items, text)
			}
		} else {
			items = append(items, c.nested())
		}
	}
	elem := byte(nbt.TagCompound)
	if !compound {
		elem = nbt.TagString
	}
	return nbt.List{Elem: elem, Items: items}
}

// argumentList builds the "with" list, whose element type comes from the
// arguments themselves: vanilla sends a list of longs for a game time
// and a list of compounds for a timeline, and the client's decoder
// rejects a list that mixes tags.
func argumentList(args []any) (nbt.List, error) {
	if len(args) == 0 {
		return nbt.List{}, nil
	}
	vals := make([]any, len(args))
	tags := make([]byte, len(args))
	compound := false
	mixed := false
	for i, a := range args {
		v, tag := argumentValue(a)
		vals[i] = v
		tags[i] = tag
		if tag == nbt.TagCompound {
			compound = true
		}
		if tag != tags[0] {
			mixed = true
		}
	}
	// NBT lists are homogeneous: once the argument types differ or any
	// argument is a compound, every primitive arg takes its empty-key
	// form {"": x} — vanilla's with:[{"":i(620)},{"":"1.61"}] on the
	// tick-sprint report — while a same-type primitive list keeps its
	// primitive element tag (the game-time long list).
	if compound || mixed {
		items := make([]any, 0, len(args))
		for i, v := range vals {
			if tags[i] != nbt.TagCompound {
				v = map[string]any{"": v}
			}
			items = append(items, v)
		}
		return nbt.List{Elem: nbt.TagCompound, Items: items}, nil
	}
	return nbt.List{Elem: tags[0], Items: vals}, nil
}

// argumentValue converts one translation argument to its NBT value and
// tag.
func argumentValue(a any) (any, byte) {
	switch v := a.(type) {
	case string:
		return v, nbt.TagString
	case int:
		return int32(v), nbt.TagInt
	case int32:
		return v, nbt.TagInt
	case int64:
		return v, nbt.TagLong
	case float32:
		return v, nbt.TagFloat
	case float64:
		return v, nbt.TagDouble
	case nestedCompound:
		value, _ := argumentValue(v.value)
		return map[string]any{v.key: value}, nbt.TagCompound
	case component:
		return v.nested(), nbt.TagCompound
	case map[string]any:
		return v, nbt.TagCompound
	}
	return "", nbt.TagString
}
