package server

import (
	"maps"
	"slices"
	"strconv"
	"strings"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/world"
)

// A book's component payload lives on ItemStack.BookWritable and
// ItemStack.BookWritten as the canonical SNBT of the component value —
// {pages:["a","b"]} for minecraft:writable_book_content and
// {author:"a",generation:0,pages:[...],resolved:0b,title:{raw:"t"}} for
// minecraft:written_book_content — keeping the flat stack
// ==-comparable while the helpers below re-parse it into the NBT or
// wire shape wherever it re-emits: the slot patch, the lectern's
// Book tag, and the show_item hover.

func (it ItemStack) hasWritableBookContent() bool {
	return !it.BookWritableRemoved && (it.ID == world.ItemIDs["writable_book"] || it.BookWritable != "")
}

// Component patches store differences from the item's defaults. An empty
// page list is implicit on a writable book, but meaningful on other items.
func (it *ItemStack) normalizeWritableBook() {
	if it.ID != world.ItemIDs["writable_book"] {
		it.BookWritableRemoved = false
		return
	}
	if it.BookWritable == "" {
		return
	}
	if pages, ok := bookContentValue(*it, false)["pages"].(nbt.List); ok && len(pages.Items) == 0 {
		it.BookWritable = ""
	}
}

// bookContentValue unpacks one of the stack's stored book payloads —
// the writable component or the written one — or nil when it carries
// neither.
func bookContentValue(it ItemStack, written bool) map[string]any {
	raw := it.BookWritable
	if written {
		raw = it.BookWritten
	}
	if raw == "" {
		return nil
	}
	t, _, err := parseSNBTTag(raw, 0)
	if err != nil || t == nil || t.kind != snbtCompound {
		return nil
	}
	m, _ := snbtToValue(t).(map[string]any)
	return m
}

// bookContentNBT is a component's emission shape — what the save codec
// and data get print. WrittenBookContent's generation, pages and
// resolved are optionalFieldOf defaults the codec leaves out at their
// zero values; WritableBookContent's pages is a required field and
// always emits.
func bookContentNBT(it ItemStack, written bool) map[string]any {
	v := bookContentValue(it, written)
	if v == nil {
		return nil
	}
	if !written {
		return map[string]any{"pages": v["pages"]}
	}
	out := map[string]any{
		"title":  v["title"],
		"author": v["author"],
	}
	if gen, _ := nbtNumber(v["generation"]); gen != 0 {
		out["generation"] = v["generation"]
	}
	if l, ok := v["pages"].(nbt.List); ok && len(l.Items) > 0 {
		out["pages"] = l
	}
	if res, _ := nbtNumber(v["resolved"]); res != 0 {
		out["resolved"] = v["resolved"]
	}
	return out
}

// bookContentFromNBT loads the book components out of a saved stack's
// components map — the inverse of bookContentNBT, refilling the
// defaults the codec omitted. Either component may be absent.
func bookContentFromNBT(comps map[string]any) (writable, written string) {
	if v, ok := comps["minecraft:writable_book_content"].(map[string]any); ok {
		pages := nbt.List{Elem: nbt.TagCompound}
		if p, ok := v["pages"].(nbt.List); ok {
			pages = p
		}
		writable = componentSNBT(map[string]any{"pages": filterableWrapList(pages)})
	}
	if v, ok := comps["minecraft:written_book_content"].(map[string]any); ok {
		out := map[string]any{
			"title":      filterableWrap(v["title"]),
			"author":     v["author"],
			"generation": int32(0),
			"pages":      nbt.List{Elem: nbt.TagCompound},
			"resolved":   int8(0),
		}
		if g := v["generation"]; g != nil {
			out["generation"] = g
		}
		if p, ok := v["pages"].(nbt.List); ok {
			out["pages"] = filterableWrapList(p)
		}
		if r := v["resolved"]; r != nil {
			out["resolved"] = r
		}
		written = componentSNBT(out)
	}
	return writable, written
}

// filterableWrap normalizes a Filterable leaf to its saved form: the
// codec always encodes {raw:X} (plus filtered when set) — the bare
// leaf only ever appears as decode input.
func filterableWrap(v any) any {
	if m, ok := v.(map[string]any); ok && len(m) <= 2 {
		if _, has := m["raw"]; has {
			return v
		}
	}
	return map[string]any{"raw": v}
}

// filterableWrapList wraps every element of a pages list.
func filterableWrapList(l nbt.List) nbt.List {
	for i, e := range l.Items {
		l.Items[i] = filterableWrap(e)
	}
	if len(l.Items) > 0 {
		l.Elem = nbt.TagCompound
	}
	return l
}

// bookCanCopy is BookCloningRecipe.canCraftCopy: the written content's
// generation must sit inside the recipe's allowedGenerations — the
// serializer default between(0,1) since the JSON omits the field.
func bookCanCopy(it ItemStack) bool {
	v := bookContentValue(it, true)
	if v == nil {
		return false
	}
	gen := nbtNumberOr(v["generation"], 0)
	return gen >= 0 && gen <= 1
}

// bookCraftCopy is WrittenBookContent.craftCopy: the same content a
// generation up.
func bookCraftCopy(raw string) string {
	t, _, err := parseSNBTTag(raw, 0)
	if err != nil || t == nil || t.kind != snbtCompound {
		return raw
	}
	m, ok := snbtToValue(t).(map[string]any)
	if !ok {
		return raw
	}
	m["generation"] = int32(nbtNumberOr(m["generation"], 0) + 1)
	return componentSNBT(m)
}

// bookResolve marks the written content resolved while preserving its pages.
func bookResolve(it ItemStack) ItemStack {
	v := bookContentValue(it, true)
	if v == nil {
		return it
	}
	if r, _ := nbtNumber(v["resolved"]); r != 0 {
		return it
	}
	v["resolved"] = int8(1)
	it.BookWritten = componentSNBT(v)
	return it
}

// resolveWrittenBook binds text to its player source, if present. The
// second result reports whether a held book should publish its new slot
// before Open Book. A placed lectern book has no player source.
func (s *Server) resolveWrittenBook(sess *Session, it ItemStack) (ItemStack, bool) {
	content := bookContentValue(it, true)
	if content == nil || nbtNumberOr(content["resolved"], 0) != 0 {
		return it, false
	}
	pages, _ := content["pages"].(nbt.List)
	for _, value := range pages.Items {
		page, ok := value.(map[string]any)
		if !ok {
			return it, false
		}
		for _, key := range [...]string{"raw", "filtered"} {
			text, present := page[key]
			if !present {
				continue
			}
			resolved, ok := s.resolveBookPage(sess, normalizedComponentNBT(text), 0)
			if !ok {
				return it, false
			}
			resolved = normalizedComponentNBT(resolved)
			if !writtenBookPageFits(resolved) {
				return bookResolve(it), false
			}
			page[key] = resolved
		}
	}
	content["resolved"] = int8(1)
	it.BookWritten = componentSNBT(content)
	return it, true
}

func (s *Server) sendHeldBookSlot(sess *Session, slot int16, it ItemStack) {
	// A chest mirrors the selected hotbar slot in the last nine menu slots.
	if sess.ver.Protocol == ProtocolVersion && slot >= slotHotbarStart && slot < slotOffhand {
		sess.windowMu.Lock()
		if w := sess.window; w != nil && w.chest != nil {
			sess.windowState = (sess.windowState + 1) & 32767
			state := sess.windowState
			menuSlot := int16(w.menuSize()-9) + slot - slotHotbarStart
			sess.windowMu.Unlock()
			_ = s.sendWindowSlot(sess, w.id, state, menuSlot, it)
			return
		}
		sess.windowMu.Unlock()
	}
	sess.invState.Add(1)
	_ = s.sendContainerSlot(sess, slot, it)
}

type bookSlotChange struct {
	before, after ItemStack
}

// The client sees the net change when the menu next broadcasts. A
// different stack can replace the book before that player pass.
func (sess *Session) queueBookSlot(slot int16, before, after ItemStack) {
	if prev, ok := sess.pendingBookSlots[slot]; ok && menuRemoteStackEqual(prev.after, before) {
		before = prev.before
	}
	if menuRemoteStackEqual(before, after) {
		delete(sess.pendingBookSlots, slot)
		return
	}
	if sess.pendingBookSlots == nil {
		sess.pendingBookSlots = make(map[int16]bookSlotChange)
	}
	sess.pendingBookSlots[slot] = bookSlotChange{before: before, after: after}
}

func (s *Server) flushPendingBookSlots(sess *Session) {
	if len(sess.pendingBookSlots) == 0 {
		return
	}
	pending := sess.pendingBookSlots
	sess.pendingBookSlots = nil
	var slots uint64
	for slot := int16(slotHotbarStart); slot < slotCount; slot++ {
		change, ok := pending[slot]
		if !ok || !menuRemoteStackEqual(sess.stackAt(slot), change.after) {
			continue
		}
		if sess.ver.Protocol != ProtocolVersion {
			s.sendHeldBookSlot(sess, slot, change.after)
			continue
		}
		slots |= 1 << slot
	}
	if slots == 0 {
		return
	}
	sess.windowMu.Lock()
	if w := sess.window; w != nil {
		for slot, change := range pending {
			if slots&(1<<slot) == 0 {
				continue
			}
			if i := menuSlotForInventory(w, slot); i < 0 || i >= w.menuSize() {
				w.rememberHiddenSlot(slot, change.before)
			}
		}
	}
	sess.windowMu.Unlock()
	sess.pendingInventoryChanges.Or(slots)
	s.flushInventoryChanges(sess)
}

// resolveBookPage operates on a detached page and preserves the original
// book when a page needs an unhandled dynamic lookup.
func (s *Server) resolveBookPage(sess *Session, text any, nbtDepth int) (any, bool) {
	node, ok := text.(map[string]any)
	if !ok {
		return text, true
	}
	if _, dynamic := node["nbt"]; dynamic {
		display, ok := s.bookNBTDisplay(sess, node, nbtDepth)
		if !ok {
			return nil, false
		}
		delete(node, "nbt")
		delete(node, "storage")
		delete(node, "entity")
		delete(node, "block")
		delete(node, "interpret")
		delete(node, "plain")
		delete(node, "separator")
		node = mergeBookPageDisplay(node, display)
	}
	if selector, ok := node["selector"].(string); ok {
		display, ok := s.bookSelectorDisplay(sess, selector, node["separator"], nbtDepth)
		if !ok {
			return nil, false
		}
		delete(node, "selector")
		delete(node, "separator")
		node = mergeBookPageDisplay(node, display)
	}
	if score, ok := node["score"].(map[string]any); ok {
		name, _ := score["name"].(string)
		objective, _ := score["objective"].(string)
		switch name {
		case "*", "@s":
			name = ""
			if sess != nil {
				name = sess.getName()
			}
		default:
			if strings.HasPrefix(name, "@") {
				return nil, false
			}
		}
		value := ""
		if entry, ok := s.board.scores[name][objective]; name != "" && ok {
			value = strconv.FormatInt(int64(entry.value), 10)
		}
		delete(node, "score")
		node["text"] = value
	}
	for _, field := range [...]string{"extra", "with"} {
		if list, ok := node[field].(nbt.List); ok {
			for i, item := range list.Items {
				resolved, ok := s.resolveBookPage(sess, nbtListItem(item), nbtDepth)
				if !ok {
					return nil, false
				}
				list.Items[i] = resolved
			}
			node[field] = list
		}
	}
	return node, true
}

// mergeBookPageDisplay retains generated siblings before authored ones.
func mergeBookPageDisplay(authored, display map[string]any) map[string]any {
	if extra, ok := authored["extra"].(nbt.List); ok {
		if generated, ok := display["extra"].(nbt.List); ok {
			extra.Items = append(generated.Items, extra.Items...)
			authored["extra"] = extra
		}
	}
	maps.Copy(display, authored)
	return display
}

// Bound recursive NBT lookups so interpreted tags cannot resolve cycles
// indefinitely. Ordinary authored component nesting uses the existing parser.
const maxBookNBTDepth = 32

// visitBookNBTSources reads each live source in selector order. A valid
// empty entity selection succeeds without visiting any source.
func (s *Server) visitBookNBTSources(sess *Session, node map[string]any, visit func(map[string]any)) bool {
	if id, ok := node["storage"].(string); ok {
		visit(s.storageRead(id))
		return true
	}
	if sess == nil {
		return false
	}
	if selector, ok := node["entity"].(string); ok {
		if selector == "@s" {
			visit(playerSaveMap(sess, s.gameTime(), s.entities))
			return true
		}
		spec, failure := parseSelector(selector, 0)
		if failure != nil || spec.variable != 'e' {
			return false
		}
		targets, failure := s.matchDataEntities(sess, spec, false, sess.dimension(), true)
		if failure != nil {
			return false
		}
		now := s.gameTime()
		for _, target := range targets {
			visit(target.saveMap(now, s.entities).m)
		}
		return true
	}
	block, ok := node["block"].(string)
	if !ok {
		return false
	}
	coords := strings.Fields(block)
	if len(coords) != 3 {
		return false
	}
	xyz, failure := s.parseBlockPos(sess, coords, 0)
	if failure != nil {
		return false
	}
	d := sess.dimension()
	pos := world.Pos{X: xyz[0], Y: xyz[1], Z: xyz[2]}
	if d == nil || s.peekChest(d, pos) == nil {
		return false
	}
	source, ok := s.blockEntitySaveMap(d, pos)
	if ok {
		visit(source)
	}
	return ok
}

// bookNBTDisplay uses the command path parser for keys and indices. A
// terminal [] expands the matching list into separate values for the page.
func (s *Server) bookNBTDisplay(sess *Session, node map[string]any, depth int) (map[string]any, bool) {
	path, ok := node["nbt"].(string)
	plain, _ := componentNumericFlag(node["plain"])
	if !ok || path == "" || plain != 0 || depth >= maxBookNBTDepth {
		return nil, false
	}
	path, all := strings.CutSuffix(path, "[]")
	steps, ok := parseNBTPath(path)
	if !ok {
		return nil, false
	}
	interpret, _ := componentNumericFlag(node["interpret"])
	authoredSeparator, hasSeparator := node["separator"]
	var values []any
	if !s.visitBookNBTSources(sess, node, func(source map[string]any) {
		if source == nil {
			return
		}
		value, found := nbtGet(source, steps)
		if !found {
			return
		}
		if !all {
			values = append(values, value)
			return
		}
		switch list := value.(type) {
		case nbt.List:
			values = append(values, list.Items...)
		case []any:
			values = append(values, list...)
		}
	}) {
		return nil, false
	}
	if interpret != 0 {
		// A TagFloat cannot be decoded as a component. Skip it before
		// joining so it contributes neither text nor a separator.
		values = slices.DeleteFunc(values, func(value any) bool {
			_, isFloat := value.(float32)
			return isFloat
		})
	}
	if len(values) == 0 {
		return map[string]any{"text": ""}, true
	}

	var separator any = ", "
	if len(values) > 1 && hasSeparator {
		separator, ok = s.resolveBookPage(sess, authoredSeparator, depth+1)
		if !ok {
			return nil, false
		}
	}
	first, ok := s.bookNBTText(sess, values[0], interpret != 0, depth+1)
	if !ok {
		return nil, false
	}
	display, ok := first.(map[string]any)
	if !ok {
		display = map[string]any{"text": first}
	}
	if len(values) == 1 {
		return display, true
	}

	extra, _ := display["extra"].(nbt.List)
	for _, entry := range values[1:] {
		part, ok := s.bookNBTText(sess, entry, interpret != 0, depth+1)
		if !ok {
			return nil, false
		}
		extra.Items = append(extra.Items, separator, part)
	}
	display["extra"] = extra
	return display, true
}

func (s *Server) bookNBTText(sess *Session, value any, interpret bool, depth int) (any, bool) {
	if !interpret {
		return component{extra: nbtPrettyElems(value)}.nested(), true
	}
	// The resolver rewrites maps and siblings in place. Detach the
	// selected tag before interpreting it as a component.
	text := normalizedComponentNBT(nbtDeepCopy(value))
	switch text.(type) {
	case string:
		return text, true
	case map[string]any:
		if componentInvalid(text) == nil {
			return s.resolveBookPage(sess, text, depth)
		}
	}
	return nil, false
}

// bookSelectorDisplay builds the selected player names before the page
// applies its style and appends its own siblings.
func (s *Server) bookSelectorDisplay(sess *Session, selector string, separator any, nbtDepth int) (map[string]any, bool) {
	if selector == "@s" {
		if sess == nil {
			return map[string]any{"text": ""}, true
		}
		return s.teamFormattedName(sess).nested(), true
	}
	if sess == nil {
		return nil, false
	}
	spec, failure := parseSelector(selector, 0)
	if failure != nil || spec.variable != 'a' {
		return nil, false
	}
	targets, failure := s.matchDataEntities(sess, spec, false, nil, true)
	if failure != nil {
		return nil, false
	}
	switch len(targets) {
	case 0:
		return map[string]any{"text": ""}, true
	case 1:
		return s.teamFormattedName(targets[0].sess).nested(), true
	}
	if separator == nil {
		separator = map[string]any{"text": ", ", "color": "gray"}
	} else {
		resolved, ok := s.resolveBookPage(sess, separator, nbtDepth)
		if !ok {
			return nil, false
		}
		separator = resolved
	}
	items := make([]any, 0, 2*len(targets)-1)
	for i, target := range targets {
		if i > 0 {
			items = append(items, separator)
		}
		items = append(items, s.teamFormattedName(target.sess).nested())
	}
	return map[string]any{"text": "", "extra": nbt.List{Items: items}}, true
}

// filterableParts unpacks a Filterable<T> codec value: a
// {raw:...,filtered:...} compound splits into its parts while any
// other value is the raw entry alone — the codec's inline form.
func filterableParts(v any) (raw, filtered any, has bool) {
	m, ok := v.(map[string]any)
	if !ok || len(m) > 2 {
		return v, nil, false
	}
	r, ok := m["raw"]
	if !ok {
		return v, nil, false
	}
	raw = r
	f, has := m["filtered"]
	return raw, f, has
}

// writeBookContentPatch emits the book-content slot-patch component —
// which rides the stack is field-level: each stored component emits
// under its own id, ascending like every other patch entry.
func writeBookContentPatch(b *protocol.Buffer, it ItemStack) {
	if v := bookContentValue(it, false); v != nil {
		b.VarInt(compWritableBook)
		writeFilterableUTFList(b, v["pages"])
	}
	if v := bookContentValue(it, true); v != nil {
		b.VarInt(compWrittenBook)
		writeFilterableUTF(b, v["title"])
		author, _ := v["author"].(string)
		b.String(author)
		gen, _ := nbtNumber(v["generation"])
		b.VarInt(int32(gen))
		writeFilterableCompList(b, v["pages"])
		res, _ := nbtNumber(v["resolved"])
		b.Bool(res != 0)
	}
}

// writeFilterableUTF writes one Filterable<String>: the raw utf8 then
// the optional filtered utf8.
func writeFilterableUTF(b *protocol.Buffer, v any) {
	raw, filtered, has := filterableParts(v)
	s, _ := raw.(string)
	b.String(s)
	b.Bool(has)
	if has {
		fs, _ := filtered.(string)
		b.String(fs)
	}
}

func writeFilterableUTFList(b *protocol.Buffer, v any) {
	l, _ := v.(nbt.List)
	b.VarInt(int32(len(l.Items)))
	for _, e := range l.Items {
		writeFilterableUTF(b, e)
	}
}

// writeFilterableCompList writes a List<Filterable<Component>> — each
// raw value is a text component (NBT), then the optional filtered
// component.
func writeFilterableCompList(b *protocol.Buffer, v any) {
	l, _ := v.(nbt.List)
	b.VarInt(int32(len(l.Items)))
	for _, e := range l.Items {
		raw, filtered, has := filterableParts(e)
		_ = nbt.WriteUnnamed(b, raw)
		b.Bool(has)
		if has {
			_ = nbt.WriteUnnamed(b, filtered)
		}
	}
}

// bookContentFromTag normalizes a writable_book_content or
// written_book_content bracket component into the canonical SNBT the
// stack stores, applying the record defaults vanilla's codec fills
// (generation 0, pages [], resolved false). Failures report the
// vanilla malformed-component error.
func bookContentFromTag(written bool, t *snbtTag) (string, bool) {
	if t.kind != snbtCompound {
		return "", false
	}
	if written {
		// title is Filterable<String>: the leaf is a plain string,
		// not a component.
		title, ok := filterableTagValue(t.vals["title"], false)
		author := t.vals["author"]
		if !ok || author == nil || author.kind != snbtString {
			return "", false
		}
		m := map[string]any{
			"title":      title,
			"author":     author.str,
			"generation": int32(0),
			"pages":      nbt.List{Elem: nbt.TagCompound},
			"resolved":   int8(0),
		}
		if g, ok := t.vals["generation"]; ok {
			if g.kind != snbtNumber {
				return "", false
			}
			n, err := strconv.Atoi(strings.TrimRight(g.num, "bBsSiIlLfFdD"))
			if err != nil {
				return "", false
			}
			m["generation"] = int32(n)
		}
		if p, ok := t.vals["pages"]; ok {
			pages, ok := filterableTagList(p, true)
			if !ok {
				return "", false
			}
			m["pages"] = pages
		}
		if r, ok := t.vals["resolved"]; ok {
			if r.kind != snbtNumber {
				return "", false
			}
			n, err := strconv.Atoi(strings.TrimRight(r.num, "bB"))
			if err != nil {
				return "", false
			}
			if n != 0 {
				m["resolved"] = int8(1)
			}
		}
		return componentSNBT(m), true
	}
	pages, ok := filterableTagList(t.vals["pages"], false)
	if !ok {
		return "", false
	}
	return componentSNBT(map[string]any{"pages": pages}), true
}

// filterableTagList converts a pages list tag into the value form.
// comp=false wants Filterable<String> leaves (writable pages), true
// Filterable<Component> leaves (written pages, any NBT shape).
func filterableTagList(t *snbtTag, comp bool) (nbt.List, bool) {
	if t == nil {
		return nbt.List{Elem: nbt.TagEnd}, false
	}
	if t.kind != snbtList {
		return nbt.List{}, false
	}
	out := nbt.List{Elem: nbt.TagEnd}
	for _, e := range t.items {
		v, ok := filterableTagValue(e, comp)
		if !ok {
			return nbt.List{}, false
		}
		out.Items = append(out.Items, v)
	}
	if len(out.Items) > 0 {
		out.Elem = nbt.TagCompound
	}
	return out, true
}

// filterableTagValue converts one Filterable entry: a compound with a
// raw key (and at most the filtered sibling) fills both slots, any
// other tag decodes into raw alone — the stored form is always the
// {raw:...} wrapper, matching how the codec encodes it.
func filterableTagValue(t *snbtTag, comp bool) (any, bool) {
	m := map[string]any{}
	if t.kind == snbtCompound {
		if raw, ok := t.vals["raw"]; ok && len(t.vals) <= 2 {
			rv, ok := filterableLeafValue(raw, comp)
			if !ok {
				return nil, false
			}
			m["raw"] = rv
			if f, ok := t.vals["filtered"]; ok {
				fv, ok := filterableLeafValue(f, comp)
				if !ok {
					return nil, false
				}
				m["filtered"] = fv
			}
			return m, true
		}
	}
	rv, ok := filterableLeafValue(t, comp)
	if !ok {
		return nil, false
	}
	m["raw"] = rv
	return m, true
}

// filterableLeafValue converts a raw/filtered leaf: comp=true accepts
// any component shape (compound, string, list — the text-component
// codec's NBT forms), comp=false wants a plain string.
func filterableLeafValue(t *snbtTag, comp bool) (any, bool) {
	if !comp {
		if t.kind != snbtString {
			return nil, false
		}
		return t.str, true
	}
	return snbtToValue(t), true
}
