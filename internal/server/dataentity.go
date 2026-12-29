package server

import (
	"bytes"
	"fmt"
	"maps"
	"math"
	"math/rand"
	"slices"
	"sort"
	"strconv"
	"strings"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/world"
)

// /data entity — get, merge, remove, modify — against live entities,
// mirroring vanilla's EntityAccessor: the target selector must resolve
// to exactly one entity (multi-match fails argument.entity.toomany
// marked at the input start; no match fails argument.entity.notfound.entity).
//
// The entity's editable state is its save map — the same field set
// Entity.saveWithId writes: Pos/Motion/Rotation/Health plus the shared
// mob fields and per-type extras (a pig carries Brain.memories, Age,
// variant, ...). Fields the entity model does not track land in
// Entity.ExtraNBT and round-trip back into the map untouched.
//
// Mutations apply the merged save back the way Entity.load does —
// absent fields revert to their type defaults (data remove ... Health
// restores max health) — then resync trackers: a set_entity_data pack
// carrying only the entries the write dirtied, followed by
// update_attributes, like vanilla's sendChanges after load.
//
// Reply shapes measured on 26.2: commands.data.entity.query carries
// the decorated entity display name plus the pretty SNBT;
// commands.data.entity.modified carries just the name. The name
// component is vanilla's entity display name: text = the raw
// CustomName string (not its parsed component) or
// entity.minecraft.<type>, insertion = the UUID, hover show_entity
// whose name mirrors the text (string for custom names, translate
// component otherwise) — and no click event, unlike the player form.
func (s *Server) runDataEntity(player string, args []string) reply {
	if len(args) < 3 {
		return componentReply(commandError("command.unknown.command"))
	}
	tgt, rep := s.resolveDataEntity(player, args[2], 3)
	if tgt == nil {
		return *rep
	}
	// Players are queryable but not writable: vanilla's EntityAccessor
	// throws commands.data.entity.invalid for the mutation verbs.
	if tgt.sess != nil && args[0] != "get" {
		return componentReply(commandError("commands.data.entity.invalid"))
	}
	save := tgt.saveMap(s.clock.count, s.entities)

	switch args[0] {
	case "get":
		var name component
		if tgt.sess != nil {
			name = s.teamFormattedName(tgt.sess)
		} else {
			name = tgt.nameComp()
		}
		target, scale, bad := readDataQuery(save.m, args[3:], 4)
		if bad != nil {
			return *bad
		}
		if scale != nil {
			return scale.reply(target, "commands.data.entity.get", name)
		}
		seq := save.seq
		if len(args) > 3 {
			seq = nil
			if steps, ok := readNBTPath(args[3], true); ok {
				if n := len(steps); n >= 2 && steps[n-2].key == "components" && steps[n-1].key == "minecraft:equippable" {
					seq = equipmentFieldOrder
				} else if n > 0 && steps[n-1].key == "Pose" && (n == 1 || passengerPath(steps[:n-1])) {
					seq = standLimbs[:]
				} else if n > 0 && steps[n-1].key == "CustomName" && (n == 1 || passengerPath(steps[:n-1])) {
					seq = nameComponentSeq
				} else if n > 0 && (steps[n-1].key == "DisplayState" || steps[n-1].key == "block_state") && (n == 1 || passengerPath(steps[:n-1])) {
					seq = entityStateSeq
				} else if n > 1 && (steps[n-2].key == "DisplayState" || steps[n-2].key == "block_state") && steps[n-1].key == "Properties" && (n == 2 || passengerPath(steps[:n-2])) {
					props, _ := target.(map[string]any)
					seq = statePropertiesSeq(props)
				} else if effectSavePath(steps) {
					seq = effectSaveSeq
				} else if passengerPath(steps) {
					seq = passengerSaveSeq
				}
			}
		}
		comp := translatable("commands.data.entity.query", name, component{extra: save.orders.elements(target, seq), text: ""})
		return dataQueryReply(comp, target, len(args) > 3)

	case "merge":
		if len(args) < 4 {
			return componentReply(commandError("command.unknown.command"))
		}
		tg, _, perr := parseSNBTCompound(args[3], 0)
		if perr != nil || tg == nil || tg.kind != snbtCompound {
			return componentReply(commandError("command.unknown.command"))
		}
		if !nbtMergeInto(save.m, snbtToValue(tg)) {
			return dataWriteUnchanged()
		}
		s.applyDataEntity(tgt, save)
		return dataWriteSuccess(translatable("commands.data.entity.modified", tgt.nameComp()), 1)

	case "remove":
		if len(args) < 4 {
			return componentReply(commandError("command.unknown.command"))
		}
		steps, ok := readNBTPath(args[3], true)
		if !ok {
			return componentReply(commandError("command.unknown.command"))
		}
		save.m = nbtDeepCopy(save.m).(map[string]any)
		removed := nbtRemove(save.m, steps)
		if removed == 0 {
			return dataWriteUnchanged()
		}
		s.applyDataEntity(tgt, save)
		return dataWriteSuccess(translatable("commands.data.entity.modified", tgt.nameComp()), removed)

	case "modify":
		if len(args) < 7 {
			return componentReply(commandError("command.unknown.command"))
		}
		op := args[4]
		steps, ok := readNBTPath(args[3], true)
		if !ok {
			return componentReply(commandError("command.unknown.command"))
		}
		rest := args[5:]
		sourceToken := 6
		var insertIdx int
		if op == "insert" {
			v, err := strconv.Atoi(rest[0])
			if err != nil || len(rest) < 2 {
				return componentReply(commandError("command.unknown.command"))
			}
			insertIdx = v
			rest = rest[1:]
			sourceToken++
		}
		sources, serr := s.modifySource(player, rest, sourceToken)
		if serr != nil {
			return *serr
		}
		// Materializing path parents must stay in the save snapshot until
		// the command applies it. Some entity extras hold nested live tags.
		save.m = nbtDeepCopy(save.m).(map[string]any)
		count, bad := modifyDataPath(save.m, args[3], steps, op, insertIdx, sources)
		if bad != nil {
			return *bad
		}
		s.applyDataEntity(tgt, save)
		return dataWriteSuccess(translatable("commands.data.entity.modified", tgt.nameComp()), count)
	}
	return componentReply(commandError("command.unknown.command"))
}

// modifySource parses a data modify source: `value <snbt>`, or
// `from`/`string` <entity sel|block x y z|storage id> [path]. String
// sources accept primitive tags and optional start and end indices.
func (s *Server) modifySource(player string, args []string, tokBase int) ([]any, *reply) {
	if len(args) < 2 {
		r := componentReply(commandError("command.unknown.command"))
		return nil, &r
	}
	var val any
	switch args[0] {
	case "value":
		tg, _, perr := parseSNBTTag(args[1], 0)
		if perr != nil || tg == nil {
			r := componentReply(commandError("command.unknown.command"))
			return nil, &r
		}
		return []any{snbtToValue(tg)}, nil
	case "from", "string":
		wantStr := args[0] == "string"
		pathIndex := 3
		switch args[1] {
		case "entity":
			if len(args) < 3 {
				return nil, errp(componentReply(commandError("command.unknown.command")))
			}
			tgt, rep := s.resolveDataEntity(player, args[2], 3)
			if tgt == nil {
				return nil, rep
			}
			val = tgt.saveMap(s.clock.count, s.entities).m
		case "block":
			_, _, be, bad := s.readDataBlock(player, args[2:], tokBase+2)
			if bad != nil {
				return nil, bad
			}
			val = be
			pathIndex = 5
		case "storage":
			if len(args) < 3 {
				r := componentReply(commandError("command.unknown.command"))
				return nil, &r
			}
			val = s.storageCompound(args[2])
		default:
			r := componentReply(commandError("command.unknown.command"))
			return nil, &r
		}
		var values []any
		var bounds []string
		if len(args) > pathIndex {
			path := args[pathIndex]
			steps, ok := readNBTPath(path, true)
			if !ok {
				return nil, errp(componentReply(commandError("command.unknown.command")))
			}
			deepest := visitDataPath(val, steps, func(match any) bool {
				values = append(values, match)
				return true
			})
			if len(values) == 0 {
				return nil, errp(dataQueryFailure("arguments.nbtpath.nothing_found", path[:steps[deepest].end]))
			}
			bounds = args[pathIndex+1:]
		} else {
			values = []any{val}
		}
		for i, value := range values {
			if !wantStr {
				// Snapshot each selected value before the target can change.
				values[i] = nbtDeepCopy(value)
				continue
			}
			converted, bad := dataSourceString(value, bounds, tokBase+pathIndex+1)
			if bad != nil {
				return nil, bad
			}
			values[i] = converted
		}
		return values, nil
	}
	r := componentReply(commandError("command.unknown.command"))
	return nil, &r
}

func dataSourceString(value any, bounds []string, tokBase int) (string, *reply) {
	var text string
	switch source := value.(type) {
	case string:
		text = source
	case int8, int16, int32, int64, float32, float64:
		text = snbtCompact(source)
	default:
		return "", errp(dataQueryFailure("commands.data.modify.expected_value", snbtCompact(value)))
	}
	if len(bounds) == 0 {
		return text, nil
	}
	return dataSubstring(text, bounds, tokBase)
}

func dataSubstring(value string, args []string, tokBase int) (string, *reply) {
	units := nbt.UTF16Units(value)
	bounds := [2]int{0, len(units)}
	for i, arg := range args {
		if i == len(bounds) {
			return "", errp(errToken("command.unknown.argument", tokBase+i))
		}
		index, err := strconv.ParseInt(arg, 10, 32)
		if err != nil {
			return "", errp(errToken("parsing.int.invalid", tokBase+i, arg))
		}
		bounds[i] = nbtRelativeIndex(int(index), len(units))
	}
	start, end := bounds[0], bounds[1]
	if start < 0 || end > len(units) || start > end {
		return "", errp(dataQueryFailure("commands.data.modify.invalid_substring", int32(start), int32(end)))
	}
	return nbt.StringFromUTF16(units[start:end]), nil
}

// snbtCompact renders the compact SNBT used in data command errors.
func snbtCompact(v any) string {
	var sb strings.Builder
	writeSNBTCompact(&sb, v)
	return sb.String()
}

func writeSNBTCompact(sb *strings.Builder, v any) {
	switch t := v.(type) {
	case map[string]any:
		sb.WriteByte('{')
		for i, k := range nbt.OrderedKeys(t) {
			if i > 0 {
				sb.WriteByte(',')
			}
			writeSNBTString(sb, k)
			sb.WriteByte(':')
			writeSNBTCompact(sb, t[k])
		}
		sb.WriteByte('}')
	case nbt.List:
		sb.WriteByte('[')
		for i, it := range t.Items {
			if i > 0 {
				sb.WriteByte(',')
			}
			writeSNBTCompact(sb, nbtListItem(it))
		}
		sb.WriteByte(']')
	case []byte:
		sb.WriteString("[B;")
		for i, b := range t {
			if i > 0 {
				sb.WriteByte(',')
			}
			sb.WriteString(strconv.Itoa(int(int8(b))))
			sb.WriteByte('B')
		}
		sb.WriteByte(']')
	case []int32:
		sb.WriteString("[I;")
		for i, n := range t {
			if i > 0 {
				sb.WriteByte(',')
			}
			sb.WriteString(strconv.Itoa(int(n)))
		}
		sb.WriteByte(']')
	case []int64:
		sb.WriteString("[L;")
		for i, n := range t {
			if i > 0 {
				sb.WriteByte(',')
			}
			sb.WriteString(strconv.FormatInt(n, 10))
			sb.WriteByte('L')
		}
		sb.WriteByte(']')
	case string:
		writeSNBTQuoted(sb, t)
	case int8:
		sb.WriteString(strconv.Itoa(int(t)) + "b")
	case int16:
		sb.WriteString(strconv.Itoa(int(t)) + "s")
	case int32:
		sb.WriteString(strconv.Itoa(int(t)))
	case int64:
		sb.WriteString(strconv.FormatInt(t, 10) + "L")
	case float32:
		sb.WriteString(javaFloatStr32(t) + "f")
	case float64:
		sb.WriteString(javaFloatStr(t) + "d")
	default:
		sb.WriteString("0")
	}
}

// writeSNBTString leaves an identifier unquoted when the caller permits it.
func writeSNBTString(sb *strings.Builder, s string) {
	plain := s != ""
	for _, r := range s {
		ok := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' ||
			r >= '0' && r <= '9' || r == '_' || r == '-' ||
			r == '.' || r == '+' || r == ':'
		if !ok {
			plain = false
			break
		}
	}
	if plain {
		sb.WriteString(s)
		return
	}
	writeSNBTQuoted(sb, s)
}

func writeSNBTQuoted(sb *strings.Builder, s string) {
	q := byte('"')
	if strings.Contains(s, "\"") && !strings.Contains(s, "'") {
		q = '\''
	}
	sb.WriteByte(q)
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == q || c == '\\' {
			sb.WriteByte('\\')
		}
		sb.WriteByte(c)
	}
	sb.WriteByte(q)
}

// dataEntity is a resolved /data entity target: a world entity or a
// player session.
type dataEntity struct {
	mob  *Entity
	sess *Session
}

// nameComp is the reply's first argument: the entity display name for
// a mob, the click-able player name for a session.
func (d *dataEntity) nameComp() component {
	if d.sess != nil {
		return playerChatComponent(d.sess)
	}
	return entityDisplayName(d.mob)
}

// entitySave is a save compound plus its write order — the order
// vanilla's saveWithoutId puts the keys, which breaks ties when two
// keys share a HashMap bucket (the pretty printer's key order).
type entitySave struct {
	m      map[string]any
	seq    []string
	orders queryItemOrders
}

// saveMap produces the entity's editable compound.
func (d *dataEntity) saveMap(now int64, ents *Manager) entitySave {
	if d.sess != nil {
		orders := make(queryItemOrders)
		return entitySave{m: orders.playerSave(d.sess, now, ents), orders: orders}
	}
	return entitySaveMap(d.mob, now, ents)
}

// applyDataEntity writes the merged save map back and resyncs trackers
// with the dirtied entries, like vanilla's post-load sendChanges. A
// merge that leaves Health at zero kills the mob outright — vanilla's
// load pushes it through die() on the next tick.
func (s *Server) applyDataEntity(d *dataEntity, save entitySave) {
	if name, _ := EntityTypeName(d.mob.Type); isMinecartName(name) || isBoatEntityName(name) {
		s.applyVehicleCommand(d.mob, save.m)
	} else {
		s.applyEntitySave(d.mob, save.m)
	}
	// Loading an empty stack removes an existing drop, even while
	// entity ticks are frozen. Do not advertise an empty stack first.
	if e := d.mob; e.Type == mustEntityType("item") && e.Item.Empty() {
		if s.entities.Remove(e.ID) {
			s.broadcastEntityRemoveIn(e.Dim, nil, []int32{e.ID})
		}
		return
	}
	// Vanilla's merge-then-die applies to LivingEntity — non-living
	// entities have no Health, so nothing gates on it (a merged item
	// must not die just because Health happened to sit at 0).
	if d.mob != nil && d.mob.Living && d.mob.Health <= 0 {
		s.mobDie(d.mob, nil, false)
	}
}

// repackTropicalVariant is TropicalFish.Variant's codec round-trip:
// the packed int decodes a pattern (ByIdMap.sparse over the 12
// packed ids, KOB/0 fallback), a base color, and a pattern color
// (DyeColor.byId's continuous-ZERO — ids outside [0,15] fall to
// WHITE), then packs back — invalid pieces normalize in place.
func repackTropicalVariant(i int32) int32 {
	var pattern int32
	switch i & 0xFFFF {
	case 0x000, 0x100, 0x200, 0x300, 0x400, 0x500,
		0x001, 0x101, 0x201, 0x301, 0x401, 0x501:
		pattern = i & 0xFFFF
	}
	base := i >> 16 & 0xFF
	if base > 15 {
		base = 0
	}
	pat := i >> 24 & 0xFF
	if pat > 15 {
		pat = 0
	}
	return pattern | base<<16 | pat<<24
}

// appendFoxTrusted is Fox.addTrustedEntity: the first free slot takes
// the reference and every further reference overwrites slot 1 — the
// read loop's forEach keeps replacing the second slot past two uuids.
func appendFoxTrusted(sl [][16]byte, u [16]byte) [][16]byte {
	if len(sl) == 0 {
		return [][16]byte{u}
	}
	if len(sl) == 1 {
		return append(sl, u)
	}
	sl[1] = u
	return sl
}

// A missing or malformed counter resets on reload. Integral tags
// do not pass through a float and lose precision.
func animalLoveTime(v any) int32 {
	n, _ := numericNBTElement[int32](v)
	return n
}

// LoveCause is decoded as a sequence of numeric UUID words. Its
// floating components truncate toward zero, unlike the timer.
func animalLoveCause(v any) ([16]byte, bool) {
	if nbtSequenceLength(v) < 4 {
		return [16]byte{}, false
	}
	var words [4]int32
	switch list := v.(type) {
	case []int32:
		copy(words[:], list)
	case []byte:
		for i := range words {
			words[i] = int32(int8(list[i]))
		}
	case []int64:
		for i := range words {
			words[i] = int32(list[i])
		}
	case nbt.List:
		for i, value := range nbtListItems(list) {
			var n int32
			switch f := value.(type) {
			case float32:
				n = int32(dataNumericResult(math.Trunc(float64(f))))
			case float64:
				n = int32(dataNumericResult(math.Trunc(f)))
			default:
				var ok bool
				if n, ok = nbtInt32(value); !ok {
					return [16]byte{}, false
				}
			}
			if i < len(words) {
				words[i] = n
			}
		}
	default:
		return [16]byte{}, false
	}
	return uuidFromInts(words[:]), true
}

// foxTrustedUUID decodes one Trusted element — the [I;a,b,c,d]
// int-array uuid form EntityReference's codec expects.
func foxTrustedUUID(v any) ([16]byte, bool) {
	var u [16]byte
	ints, ok := v.([]int32)
	if !ok || len(ints) != 4 {
		return u, false
	}
	for j, n := range ints {
		u[j*4] = byte(n >> 24)
		u[j*4+1] = byte(n >> 16)
		u[j*4+2] = byte(n >> 8)
		u[j*4+3] = byte(n)
	}
	return u, true
}

// componentFromStored parses a stored CustomName back into the
// component vanilla keeps: a serialized component (comp) decodes its
// SNBT/JSON form; literal storage stays the raw text — vanilla's CODEC
// reads STRING tags through Component.literal, never re-parsing.
func componentFromStored(s string, comp bool) component {
	t := strings.TrimSpace(s)
	if comp && t != "" && (t[0] == '{' || t[0] == '[') {
		if tag, _, err := parseSNBTTag(t, 0); err == nil && tag != nil {
			return componentFromAny(normalizedComponentNBT(snbtToValue(tag)))
		}
	}
	return component{text: s}
}

// storedComponentArg is the hover-name value for a stored CustomName
// — parsed components ride as their map form so the tree renders the
// component's keys.
func storedComponentArg(s string, comp bool) any {
	t := strings.TrimSpace(s)
	if comp && t != "" && (t[0] == '{' || t[0] == '[') {
		if tag, _, err := parseSNBTTag(t, 0); err == nil && tag != nil {
			return normalizedComponentNBT(snbtToValue(tag))
		}
	}
	return s
}

// storedComponentEqual compares two stored component strings by their
// parsed codec value — `{"translate":"x"}` and `{translate:"x"}`
// are the same component in different notations.
func storedComponentEqual(a string, aComp bool, b string, bComp bool) bool {
	av := storedComponentArg(a, aComp)
	bv := storedComponentArg(b, bComp)
	return aComp == bComp && fmt.Sprintf("%v", av) == fmt.Sprintf("%v", bv)
}

// Entity display names remove click actions from the name and its siblings;
// the stored component and its other nested content remain unchanged.
func entityNameWithoutClicks(value any) any {
	v, ok := value.(map[string]any)
	if !ok {
		return value
	}
	result := maps.Clone(v)
	delete(result, "click_event")
	if extra, ok := v["extra"].(nbt.List); ok {
		items := make([]any, len(extra.Items))
		for i, item := range extra.Items {
			items[i] = entityNameWithoutClicks(item)
		}
		result["extra"] = nbt.List{Elem: extra.Elem, Items: items}
	}
	return normalizedComponentNBT(result)
}

// entityDisplayName builds vanilla's decorated entity name component:
// the stored CustomName parsed back into its component (translate,
// text, …) or the entity.<type> translation, insertion = the UUID
// string, and a show_entity hover whose name mirrors the name's
// serialized form.
func entityDisplayName(e *Entity) component {
	typeName, ok := EntityTypeName(e.Type)
	if !ok {
		typeName = "pig"
	}
	u := e.UUID
	uuidInts := []int32{
		int32(u[0])<<24 | int32(u[1])<<16 | int32(u[2])<<8 | int32(u[3]),
		int32(u[4])<<24 | int32(u[5])<<16 | int32(u[6])<<8 | int32(u[7]),
		int32(u[8])<<24 | int32(u[9])<<16 | int32(u[10])<<8 | int32(u[11]),
		int32(u[12])<<24 | int32(u[13])<<16 | int32(u[14])<<8 | int32(u[15]),
	}
	uuidStr := fmt.Sprintf("%x-%x-%x-%x-%x", u[0:4], u[4:6], u[6:8], u[8:10], u[10:16])
	var nameArg any
	var comp component
	if e.CustomName != "" {
		nameArg = entityNameWithoutClicks(storedComponentArg(e.CustomName, e.CustomNameComp))
		comp = componentFromAny(nameArg)
	} else {
		key := "entity.minecraft." + typeName
		// An item entity uses its stack's name, including Air for an empty stack.
		if typeName == "item" {
			key = itemDisplayKey("minecraft:air")
			if !e.Item.Empty() {
				key = itemDisplayKey(mustItemName(e.Item.ID))
			}
		}
		// A villager's name is profession-qualified — the none
		// profession names itself entity.minecraft.villager.none.
		if typeName == "villager" || typeName == "zombie_villager" {
			if prof, ok := villagerProfessionNames[e.VillagerProfID]; ok {
				key += "." + prof
			}
		}
		nameArg = map[string]any{"translate": key}
		comp = component{translate: key}
	}
	comp.insertion = uuidStr
	comp.hover = map[string]any{
		"name":   nameArg,
		"action": "show_entity",
		"id":     "minecraft:" + typeName,
		"uuid":   uuidInts,
	}
	return comp
}

// entitySaveMap builds the mob save compound. The field set matches
// what a summoned entity reports: the shared entity fields, the living
// fields, and the type's extras. Keys absent from the entity model
// (Invulnerable, ...) emit their summon defaults; ExtraNBT then
// overlays any data-written extras. ents resolves leash holders — the
// leash key's shape depends on the holder being a knot or an entity.
func entitySaveMap(e *Entity, now int64, ents *Manager) entitySave {
	typeName, _ := EntityTypeName(e.Type)
	x, z := e.X, e.Z
	if ents != nil && e.Riding != 0 {
		if vehicle, ok := ents.Get(e.Riding); ok {
			x, z = vehicle.X, vehicle.Z
		}
	}
	// The tracker keeps the sign from TNT's bounce. Its saved
	// DoubleTag canonicalizes zero even when that velocity is negative.
	vy := e.MotionY
	if e.Type == mustEntityType("tnt") {
		vy += 0
	}
	m := map[string]any{
		"Air":          e.AirSupply,
		"Fire":         int16(e.FireTicks),
		"Invulnerable": nbtBool(e.Invulnerable),
		"Motion": nbt.List{Elem: nbt.TagDouble, Items: []any{
			e.MotionX, vy, e.MotionZ,
		}},
		"OnGround":       nbtBool(e.Grounded),
		"PortalCooldown": e.PortalCooldown,
		"Pos":            nbt.List{Elem: nbt.TagDouble, Items: []any{x, e.Y, z}},
		// FloatTag canonicalizes signed zero in an entity rotation.
		// The movement reply still carries the original float signs.
		"Rotation": nbt.List{Elem: nbt.TagFloat, Items: []any{e.Yaw + 0, e.Pitch + 0}},
		"UUID": []int32{
			int32(e.UUID[0])<<24 | int32(e.UUID[1])<<16 | int32(e.UUID[2])<<8 | int32(e.UUID[3]),
			int32(e.UUID[4])<<24 | int32(e.UUID[5])<<16 | int32(e.UUID[6])<<8 | int32(e.UUID[7]),
			int32(e.UUID[8])<<24 | int32(e.UUID[9])<<16 | int32(e.UUID[10])<<8 | int32(e.UUID[11]),
			int32(e.UUID[12])<<24 | int32(e.UUID[13])<<16 | int32(e.UUID[14])<<8 | int32(e.UUID[15]),
		},
		"fall_distance": e.FallDist,
	}
	// Entity.save writes TicksFrozen only while above zero.
	if e.TicksFrozen > 0 {
		m["TicksFrozen"] = e.TicksFrozen
	}
	// AbstractHurtingProjectile.addAdditionalSaveData writes
	// acceleration_power unconditionally (read default 0.1).
	if hurtingProjectileTypes[typeName] {
		m["acceleration_power"] = e.AccelPower
	}
	if typeName == "fireball" || typeName == "ghast" {
		m["ExplosionPower"] = e.ExplosionPower
	}
	// Projectile.addAdditionalSaveData: Owner is the [I;] uuid array
	// while set, LeftOwner only once latched, HasBeenShot
	// unconditionally — the shared projectile tail every
	// arrowTickStep type carries.
	if hurtingProjectileTypes[typeName] || projectileTickTypes[typeName] {
		if e.HasProjOwner {
			m["Owner"] = uuidInts(e.ProjOwner)
		}
		if e.LeftOwner {
			m["LeftOwner"] = nbtBool(true)
		}
		m["HasBeenShot"] = nbtBool(e.HasBeenShot)
	}
	if typeName == "tnt" {
		e.savePrimedTNT(m)
	}
	if projectileItemName(typeName) != "" && !e.Item.Empty() {
		m["Item"] = itemNBT(e.Item)
	}
	if typeName == "firework_rocket" {
		m["Life"] = e.RocketLife
		m["LifeTime"] = e.Fuse
		m["ShotAtAngle"] = nbtBool(e.ShotAtAngle)
		m["FireworksItem"] = itemNBT(rocketItem(e))
	}
	// AbstractArrow.addAdditionalSaveData's tail — every key except
	// inBlockState and weapon is unconditional: life short, shake
	// byte, inGround/pickup/damage/crit/PierceLevel/SoundEvent/item.
	if typeName == "arrow" || typeName == "spectral_arrow" || typeName == "trident" {
		m["life"] = int16(e.arrowLife)
		if typeName == "spectral_arrow" {
			m["Duration"] = e.spectralDuration()
		}
		if typeName == "trident" {
			m["DealtDamage"] = nbtBool(e.tridentDealt)
		}
		if e.arrowHasBlock {
			m["inBlockState"] = saveEntityBlockState(e.arrowStuckBlock)
		}
		m["shake"] = int8(e.arrowShake)
		m["inGround"] = nbtBool(e.arrowStuck || e.tridentStuck)
		m["pickup"] = int8(e.arrowPickup)
		m["damage"] = e.arrowBaseDamage()
		m["crit"] = nbtBool(e.arrowCrit)
		m["PierceLevel"] = int8(e.arrowPierce)
		snd := e.arrowSound
		if snd == "" {
			snd = "entity.arrow.hit"
			if typeName == "trident" {
				snd = "item.trident.hit_ground"
			}
		}
		m["SoundEvent"] = "minecraft:" + snd
		item := e.arrowItem
		if item == "" {
			item = typeName // arrow, spectral_arrow, trident —
			// each type's pickup stack id shares its entity name.
		}
		m["item"] = map[string]any{"id": "minecraft:" + item, "count": int32(1)}
		if e.arrowWeapon != "" {
			m["weapon"] = map[string]any{"id": "minecraft:" + e.arrowWeapon, "count": int32(1)}
		}
	}
	// WitherSkull's own write also emits dangerous unconditionally
	// (putBoolean, not the is-set gate).
	// EndCrystal / EnderDragon addAdditionalSaveData.
	crystalSaveFields(e, m)
	dragonSaveFields(e, m)
	if typeName == "wither_skull" {
		m["dangerous"] = nbtBool(e.Dangerous)
	}
	// LivingEntity.save adds the living block — carts, boats and
	// other non-living entities emit the shared set only.
	if e.Living {
		m["AbsorptionAmount"] = e.AbsorptionAmount
		if typeName != "armor_stand" {
			m["CanPickUpLoot"] = nbtBool(e.CanPickUpLoot)
		}
		m["DeathTime"] = int16(e.deathTicks)
		m["FallFlying"] = int8(0)
		if e.FallFlying {
			m["FallFlying"] = int8(1)
		}
		m["Health"] = e.Health
		m["HurtTime"] = e.HurtTime
		if typeName != "armor_stand" {
			m["LeftHanded"] = nbtBool(e.LeftHanded)
			// Mob.addAdditionalSaveData writes NoAI only while set —
			// the absent key reads back as the false default.
			if e.NoAI {
				m["NoAI"] = nbtBool(true)
			}
			m["PersistenceRequired"] = nbtBool(e.PersistenceRequired)
		}
		m["current_impulse_context_reset_grace_time"] = int32(0)
		// AgeableMob.addAdditionalSaveData: the age triple always
		// while canBeABaby; Animal declares InLove independently —
		// adult-only Animals (frog, parrot, ...) emit it too.
		if ageableTypes[typeName] {
			m["Age"] = e.Age
			m["ForcedAge"] = e.ForcedAge
			m["AgeLocked"] = nbtBool(e.AgeLocked)
		} else if typeName == "tadpole" {
			// Tadpole saves its independent counter and lock, but no
			// AgeableMob ForcedAge or baby state.
			m["Age"] = e.Age
			m["AgeLocked"] = nbtBool(e.AgeLocked)
		}
		if animalTypes[typeName] {
			m["InLove"] = e.InLove
			if e.hasLoveCause {
				m["LoveCause"] = uuidInts(e.loveCause)
			}
		}
	}
	if e.CustomName != "" {
		m["CustomName"] = componentNBTValue(e.CustomName, e.CustomNameComp)
	}
	if e.Living {
		equipMob := map[string]any{}
		for slot, name := range equipSlotNames {
			if it := mobSlotStack(e, byte(slot)); !it.Empty() {
				equipMob[name] = itemNBT(it)
			}
		}
		if len(equipMob) > 0 {
			m["equipment"] = equipMob
		}
	}
	if e.Living {
		// The two equipment slots only precede the cargo in the menu.
		// Saved Items start at zero, independently of saddle and body armor.
		if mountScreenTypes[typeName] {
			// Camel.isTamed() is hardcoded true — camel and
			// camel_husk write 1b unconditionally; the rest take
			// the DATA_ID_FLAGS bit.
			m["Tame"] = nbtBool(e.Tamed || typeName == "camel" || typeName == "camel_husk")
			// AbstractHorse.addAdditionalSaveData's tail: Bred and
			// EatingHaystack are flag bits 0x08/0x10, Temper the
			// plain int, Owner a nullable EntityReference.
			m["Bred"] = nbtBool(e.Bred)
			m["EatingHaystack"] = nbtBool(e.EatingHaystack)
			m["Temper"] = e.Temper
			if e.mountOwnerSet {
				m["Owner"] = uuidInts(e.ownerUUID)
			}
			// Horse.addAdditionalSaveData writes Variant always —
			// the packed type|markings int (default 0).
			if typeName == "horse" {
				m["Variant"] = e.Variant
			}
		}
		if chestedMountTypes[typeName] {
			m["ChestedHorse"] = nbtBool(e.HasChest)
			if e.HasChest {
				items := itemsNBT(e.MountInv)
				if len(items.Items) == 0 {
					items.Elem = nbt.TagEnd
				}
				m["Items"] = items
			}
		}
		if llamaDecorTypes[typeName] {
			m["Strength"] = e.Strength
			m["Variant"] = e.LlamaVariant
		}
		// TraderLlama/WanderingTrader addAdditionalSaveData — the
		// trader-family despawn countdown.
		if typeName == "trader_llama" || typeName == "wandering_trader" {
			m["DespawnDelay"] = e.DespawnDelay
		}
		// The Zombie/AbstractPiglin/Zoglin hierarchies declare IsBaby —
		// AgeableMob types carry Age instead.
		if isBabyTypes[typeName] {
			m["IsBaby"] = nbtBool(e.Baby)
		}
		// Creeper.addAdditionalSaveData: powered + the fuse window +
		// blast radius and an explicit ignition byte, including false.
		if typeName == "creeper" {
			m["powered"] = nbtBool(e.Powered)
			m["Fuse"] = int16(e.MaxSwell)
			m["ExplosionRadius"] = int8(e.BlastPower)
			m["ignited"] = nbtBool(e.Ignited)
		}
		// EnderMan.addAdditionalSaveData: carriedBlockState packs the
		// BlockState codec — Name plus every property the default
		// state defines (grass_block reads Properties snowy:false);
		// the empty Optional drops the key entirely.
		if typeName == "enderman" && e.EnderCarryName != "" {
			bs := map[string]any{"Name": "minecraft:" + e.EnderCarryName}
			if st, ok := world.BlockStateOf(e.EnderCarryName, e.EnderCarryProps); ok {
				if _, props, ok2 := world.DescribeState(st); ok2 && len(props) > 0 {
					pc := map[string]any{}
					for pk, pv := range props {
						pc[pk] = pv
					}
					bs["Properties"] = pc
				}
			}
			m["carriedBlockState"] = bs
		}
		// Sheep.writeAdditionalSaveData: Sheared + the dye Color byte.
		if typeName == "sheep" {
			m["Sheared"] = nbtBool(e.Sheared)
			m["Color"] = e.Color
		}
		// Chicken.writeAdditionalSaveData: the jockey flag + the egg
		// countdown live alongside the sheep pair. Vanilla also emits
		// variant/sound_variant — mc-go has no variant field yet, so
		// the keyed pair is what read/write parity can assert.
		if typeName == "chicken" {
			m["IsChickenJockey"] = nbtBool(e.ChickenJockey)
			m["EggLayTime"] = e.EggLayTime
		}
		// MushroomCow.addAdditionalSaveData writes Type always and
		// stew_effects only while a flower eat's effects are pending.
		if typeName == "mooshroom" {
			m["Type"] = "red"
			if e.MooshroomVariant == 1 {
				m["Type"] = "brown"
			}
			if e.StewEffects != "" {
				var lst []any
				for _, ef := range strings.Split(e.StewEffects, ",") {
					n, d, _ := strings.Cut(ef, ":")
					di, _ := strconv.Atoi(d)
					lst = append(lst, map[string]any{"id": "minecraft:" + n, "duration": int32(di)})
				}
				m["stew_effects"] = nbt.List{Elem: nbt.TagCompound, Items: lst}
			}
		}
		// SnowGolem.writeAdditionalSaveData carries the Pumpkin flag.
		if typeName == "snow_golem" {
			m["Pumpkin"] = nbtBool(e.Pumpkin)
		}
		// Bogged.addAdditionalSaveData writes the lowercase "sheared" tag.
		if typeName == "bogged" {
			m["sheared"] = nbtBool(e.Sheared)
		}
		// Axolotl/Parrot/TropicalFish: the variant LEGACY_CODEC int.
		if typeName == "axolotl" || typeName == "parrot" || typeName == "tropical_fish" {
			m["Variant"] = e.Variant
		}
		// AbstractFish.FromBucket — every bucketable fish writes it;
		// axolotl's own save writes the same key (its slot is 20).
		if abstractFishTypes[typeName] || typeName == "axolotl" {
			m["FromBucket"] = nbtBool(e.FromBucket)
		}
		if typeName == "bat" {
			m["BatFlags"] = int8(e.BatFlags)
		}
		if typeName == "pufferfish" {
			m["PuffState"] = e.PuffState
		}
		// Rabbit's pair: RabbitType + the MoreCarrotTicks countdown.
		if typeName == "rabbit" {
			m["RabbitType"] = e.Variant
			m["MoreCarrotTicks"] = e.MoreCarrotTicks
		}
		// Fox's Type serializes the enum NAME ("red"/"snow");
		// Trusted and the three pose bools write unconditionally.
		if typeName == "camel" || typeName == "camel_husk" {
			// addAdditionalSaveData writes the pose-transition tick
			// unconditionally.
			m["LastPoseTick"] = e.LastPoseTick
		}
		if typeName == "fox" {
			// Trusted emits as a list of int-array uuids (empty on a
			// fox summoned without the key) — the summon tag takes a
			// single flat [I;] uuid, the save writes the list form.
			trusted := nbt.List{Elem: nbt.TagCompound}
			if len(e.FoxTrusted) > 0 {
				trusted = nbt.List{Elem: nbt.TagIntArray}
				for _, u := range e.FoxTrusted {
					trusted.Items = append(trusted.Items, []int32{
						int32(u[0])<<24 | int32(u[1])<<16 | int32(u[2])<<8 | int32(u[3]),
						int32(u[4])<<24 | int32(u[5])<<16 | int32(u[6])<<8 | int32(u[7]),
						int32(u[8])<<24 | int32(u[9])<<16 | int32(u[10])<<8 | int32(u[11]),
						int32(u[12])<<24 | int32(u[13])<<16 | int32(u[14])<<8 | int32(u[15]),
					})
				}
			}
			m["Trusted"] = trusted
			m["Sleeping"] = nbtBool(e.Sleeping)
			m["Type"] = "red"
			if e.Variant == 1 {
				m["Type"] = "snow"
			}
			m["Sitting"] = nbtBool(e.Sitting)
			m["Crouching"] = nbtBool(e.Crouching)
		}
		if typeName == "goat" {
			m["IsScreamingGoat"] = nbtBool(e.Goat.Screaming)
			m["HasLeftHorn"] = nbtBool(!e.Goat.MissingLeft)
			m["HasRightHorn"] = nbtBool(!e.Goat.MissingRight)
		}
		// Panda's gene pair writes as strings.
		if typeName == "panda" {
			m["MainGene"] = orStr(e.GeneMain, "normal")
			m["HiddenGene"] = orStr(e.GeneHidden, "normal")
		}
		// Holder-codec variants write the namespaced registry name;
		// the defined default applies when the summon left the key
		// out. Vanilla emits variant always, sound_variant on the
		// types that register one (frog has none).
		if holderVariantIDs[typeName] != nil {
			m["variant"] = "minecraft:" + orStr(e.VariantName, holderVariantDefault[typeName])
		}
		if holderSoundVariantIDs[typeName] != nil {
			m["sound_variant"] = "minecraft:" + orStr(e.SoundVariant, "classic")
		}
		// Salmon$Variant serializes its StringRepresentable name.
		if typeName == "salmon" {
			m["type"] = orStr(e.VariantName, "medium")
		}
		// Cat's and Wolf's CollarColor writes unconditionally as a
		// dye legacy-id byte — the defined default RED(14) applies
		// when the summon tag left the key out.
		if typeName == "cat" || typeName == "wolf" {
			m["CollarColor"] = int8(collarColorValue(e))
		}
		// Sitting is always present. Only owned animals save a UUID.
		if hasTamableOwner(typeName) {
			m["Sitting"] = nbtBool(e.Sitting)
			if e.tamed {
				m["Owner"] = uuidInts(e.ownerUUID)
			}
		}
		// AbstractPiglin and Hoglin declare the zombification pair.
		if overworldZombifyTypes[typeName] {
			m["IsImmuneToZombification"] = nbtBool(e.ImmuneToZombification)
			m["TimeInOverworld"] = e.TimeInOverworld
		}
		if typeName == "piglin" {
			m["CannotHunt"] = nbtBool(e.CannotHunt)
			m["Inventory"] = e.piglinInventoryNBT()
		}
		// PatrollingMonster declares PatrolLeader/Patrolling and the
		// nullable patrol_target BlockPos.
		if patrollingTypes[typeName] {
			m["PatrolLeader"] = nbtBool(e.PatrolLeader)
			m["Patrolling"] = nbtBool(e.Patrolling)
			if e.HasPatrolTarget {
				m["patrol_target"] = []int32{
					int32(e.PatrolTarget.X), int32(e.PatrolTarget.Y), int32(e.PatrolTarget.Z),
				}
			}
		}
	}
	// Entity.saveWithoutId writes Silent/NoGravity/CustomNameVisible
	// only while set.
	if e.Silent {
		m["Silent"] = int8(1)
	}
	if e.NoGravity {
		m["NoGravity"] = int8(1)
	}
	if e.CustomNameVisible {
		m["CustomNameVisible"] = int8(1)
	}
	if e.Living {
		// Bee.addAdditionalSaveData writes the bee fields in order:
		// hive_pos/flower_pos storeNullable BlockPos [I;3] pairs,
		// HasNectar/HasStung bytes, then the pollination/hive ints
		// TicksSincePollination, CannotEnterHiveTicks and
		// CropsGrownSincePollination.
		if typeName == "bee" {
			if e.BeeHivePosSet {
				m["hive_pos"] = []int32{e.BeeHivePos[0], e.BeeHivePos[1], e.BeeHivePos[2]}
			}
			if e.BeeFlowerPosSet {
				m["flower_pos"] = []int32{e.BeeFlowerPos[0], e.BeeFlowerPos[1], e.BeeFlowerPos[2]}
			}
			m["HasNectar"] = nbtBool(e.HasNectar)
			m["HasStung"] = nbtBool(e.Stung)
			m["TicksSincePollination"] = e.TicksSincePollination
			m["CannotEnterHiveTicks"] = e.CannotEnterHive
			m["CropsGrownSincePollination"] = e.CropsGrownSincePoll
		}
		// Mob.addAdditionalSaveData writes the home pair only while
		// hasHome — home_radius int plus the home_pos BlockPos list.
		if e.HasHome {
			m["home_radius"] = e.HomeRadius
			m["home_pos"] = []int32{
				int32(e.HomePos.X), int32(e.HomePos.Y), int32(e.HomePos.Z),
			}
		}
		// Turtle.addAdditionalSaveData's home_pos is the turtle's own
		// field, written after Mob's restriction pair and so taking
		// the key — no home_radius rides along. has_egg follows.
		if typeName == "turtle" {
			m["home_pos"] = []int32{
				int32(e.TurtleHome.X), int32(e.TurtleHome.Y), int32(e.TurtleHome.Z),
			}
			m["has_egg"] = nbtBool(e.HasEgg)
		}
		// Raider.addAdditionalSaveData writes Wave + CanJoinRaid always
		// and RaidId only while the raider is flagged into a raid.
		if raidRaiderType(typeName) {
			m["Wave"] = e.Wave
			if e.CanJoinRaid {
				m["CanJoinRaid"] = int8(1)
			} else {
				m["CanJoinRaid"] = int8(0)
			}
			if e.Raid != nil {
				m["RaidId"] = int32(e.Raid.id)
			}
		}
		if chances := savedDropChances(e); len(chances) > 0 {
			m["drop_chances"] = chances
		}
	}
	if typeName == "item" {
		// ItemEntity.addAdditionalSaveData: the carried stack and the
		// pickup-delay countdown; Owner/Thrower only serialize when set.
		m["Health"] = int16(e.ItemHP)
		m["Age"] = int16(e.ItemAge)
		if !e.Item.Empty() {
			m["Item"] = itemNBT(e.Item)
		}
		m["PickupDelay"] = int16(e.PickupDelay)
		if e.HasOwner {
			m["Owner"] = uuidInts(e.Owner)
		}
		if e.HasThrowerUUID {
			m["Thrower"] = uuidInts(e.ThrowerUUID)
		}
	}
	if typeName == "skeleton" {
		m["StrayConversionTime"] = int32(-1)
		if e.FreezeConv {
			m["StrayConversionTime"] = e.ConversionTime
		}
	}
	// The Zombie hierarchy writes CanBreakDoors plus the live
	// water-conversion pair; NeutralMob types carry anger_end_time.
	if zombieTypes[typeName] {
		m["CanBreakDoors"] = nbtBool(e.CanBreakDoors)
		// Vanilla's inWaterTime field defaults to -1 and only counts
		// while the conversion is armed — a non-converting zombie
		// saves -1, not 0.
		if e.WaterConv {
			m["InWaterTime"] = e.inWaterTime
		} else {
			m["InWaterTime"] = int32(-1)
		}
		if e.WaterConv {
			m["DrownedConversionTime"] = e.ConversionTime
		} else {
			m["DrownedConversionTime"] = int32(-1)
		}
	}
	if neutralAngryTypes[typeName] {
		// NeutralMob.addPersistentAngerSaveData: anger_end_time is the
		// absolute game-time the persistent anger lapses, NO_ANGER_END_TIME
		// (-1) while unarmed; angry_at rides only while a provocation
		// target reference exists (EntityReference -> UUID [I;4]).
		m["anger_end_time"] = angerEndSynced(e)
		// Anger arming rides HurtByTargetGoal on vanilla — a NoAI mob
		// provoked by /damage keeps both keys unarmed, but the summon
		// tag's explicit angry_at emits regardless (AngryAtSet marks
		// the NBT path).
		if e.AngryAt != ([16]byte{}) && (!e.NoAI || e.AngryAtSet) {
			m["angry_at"] = uuidInts(e.AngryAt)
		}
	}
	if e.Living {
		// Living mobs have a Brain compound. Modeled memories are
		// filled by the entity-specific save code below.
		if e.glowTag {
			m["Glowing"] = int8(1)
		}
		m["Brain"] = map[string]any{"memories": map[string]any{}}
		m["attributes"] = mobAttrPack(e, typeName)
		e.wpIcon.saveTo(m)
		// LivingEntity.save adds active_effects after attributes; it
		// is absent entirely when the effect map is empty.
		if len(e.Effects) > 0 {
			m["active_effects"] = mobEffectsNBT(e.Effects, now)
		}
	}
	// The cart family rides VehicleEntity — FlippedRotation/HasTicked
	// come from AbstractMinecart.save; the variant fields each
	// subtype's addAdditionalSaveData appends.
	if isMinecartName(typeName) {
		m["FlippedRotation"] = int8(0)
		m["HasTicked"] = int8(0)
	}
	if extra, ok := entitySaveExtras[typeName]; ok {
		for k, v := range extra {
			// Deep-copied: a /data write into an extra (say
			// Brain.memories.zzk) must not mutate the shared table —
			// vanilla's load drops it before the next save anyway.
			m[k] = nbtDeepCopy(v)
		}
		// Age reads the live counter, not the template's 0.
		if _, has := extra["Age"]; has {
			m["Age"] = e.Age
		}
	}
	extraKeys := nbt.OrderedKeys(e.ExtraNBT)
	for k, v := range e.ExtraNBT {
		m[k] = v
	}
	if isCubeMob(typeName) {
		m["Size"] = cubeSizeOf(e) - 1
		m["wasOnGround"] = nbtBool(e.CubeWasGround)
		if typeName == "sulfur_cube" {
			timers := e.sulfurTimers()
			m["fuse"] = timers.fuse
			m["pickup_timer"] = timers.pickup
			m["from_bucket"] = nbtBool(e.FromBucket)
			m["CanPickUpLoot"] = nbtBool(e.BodyItem.Empty())
		}
	}
	if typeName == "command_block_minecart" {
		commandMinecartSavedFields(e, m)
	}
	if typeName == "armor_stand" {
		armorStandSavedFields(e, m)
	}
	if typeName == "villager" || typeName == "wandering_trader" {
		merchantSavedFields(e, typeName, m)
	}
	vehicleSavedFields(e, typeName, m)
	if typeName == "experience_orb" {
		orbSavedFields(e, m)
	}
	if typeName == "area_effect_cloud" {
		m["DurationOnUse"] = e.CloudDurationOnUse
	}
	if typeName == "allay" {
		// Allay.addAdditionalSaveData's putLong — emitted always,
		// even at 0.
		m["DuplicationCooldown"] = e.DupCooldown
		e.saveAllayMemory(m)
	}
	// LeashData.save: leash:[I;x,y,z] for a knot holder,
	// leash:[I;a,b,c,d] (the UUID int-array) for an entity holder.
	if e.Living && e.LeashHolder != 0 && ents != nil {
		if h, ok := ents.Get(e.LeashHolder); ok {
			if hn, _ := EntityTypeName(h.Type); hn == "leash_knot" {
				m["leash"] = []int32{int32(h.X), int32(h.Y), int32(h.Z)}
			} else {
				m["leash"] = []int32{
					int32(h.UUID[0])<<24 | int32(h.UUID[1])<<16 | int32(h.UUID[2])<<8 | int32(h.UUID[3]),
					int32(h.UUID[4])<<24 | int32(h.UUID[5])<<16 | int32(h.UUID[6])<<8 | int32(h.UUID[7]),
					int32(h.UUID[8])<<24 | int32(h.UUID[9])<<16 | int32(h.UUID[10])<<8 | int32(h.UUID[11]),
					int32(h.UUID[12])<<24 | int32(h.UUID[13])<<16 | int32(h.UUID[14])<<8 | int32(h.UUID[15]),
				}
			}
		}
	}
	// A vehicle emits Passengers only while non-empty (each child
	// through saveAsPassenger: own save + "id"). Native saved Pos uses
	// the direct vehicle X/Z and the rider Y; runtime seats stay distinct.
	if len(e.Passengers) > 0 && ents != nil {
		list := nbt.List{Elem: nbt.TagCompound}
		for _, pid := range e.Passengers {
			pe, ok := ents.passengerRecord(e, pid)
			if !ok {
				continue
			}
			pm := entitySaveMap(pe, now, ents).m
			if pn, ok := EntityTypeName(pe.Type); ok {
				pm["id"] = "minecraft:" + pn
			}
			list.Items = append(list.Items, pm)
		}
		if len(list.Items) > 0 {
			m["Passengers"] = list
		}
	}
	seq := append([]string{}, entitySaveSeq...)
	if typeName == "tnt" {
		seq = append(seq, "fuse", "block_state", "explosion_power", "owner")
	}
	seq = append(seq, extraKeys...)
	return entitySave{m: m, seq: seq}
}

// nbtDeepCopy clones a save-map value — maps and lists share tables
// between the per-type extras and a live save, so writes must not
// leak through the reference.
func nbtDeepCopy(v any) any {
	switch t := v.(type) {
	case map[string]any:
		m := make(map[string]any, len(t))
		for k, vv := range t {
			m[k] = nbtDeepCopy(vv)
		}
		return m
	case nbt.List:
		items := make([]any, len(t.Items))
		for i, it := range t.Items {
			items[i] = nbtDeepCopy(it)
		}
		return nbt.List{Elem: t.Elem, Items: items}
	case []any:
		out := make([]any, len(t))
		for i, it := range t {
			out[i] = nbtDeepCopy(it)
		}
		return out
	case []byte:
		return append([]byte{}, t...)
	case []int32:
		return append([]int32{}, t...)
	case []int64:
		return append([]int64{}, t...)
	}
	return v
}

// entitySaveSeq is the order vanilla's Entity.saveWithoutId writes
// the shared fields — bucket order is fixed by hash, but same-bucket
// keys come out in write order, so the pretty printer's key order
// needs this sequence as the tie-break.
// Only direct seat lists and their elements are saved entities. A
// subfield such as Passengers[0].Brain has its own compound ordering.
func passengerPath(steps []nbtPathStep) bool {
	for i, st := range steps {
		if (i%2 == 0 && st.key != "Passengers") || (i%2 == 1 && !st.isIndex) {
			return false
		}
	}
	return len(steps) > 0
}

// An effect can also be selected directly or inside a passenger.
// Its icon and hidden value share a bucket in the saved compound.
var effectSaveSeq = []string{"id", "amplifier", "duration", "ambient", "show_particles", "show_icon", "hidden_effect"}

func effectSavePath(path []nbtPathStep) bool {
	for len(path) >= 2 && path[0].key == "Passengers" && path[1].isIndex {
		path = path[2:]
	}
	if len(path) == 0 || path[0].key != "active_effects" {
		return false
	}
	if len(path) == 1 {
		return true
	}
	if !path[1].isIndex {
		return false
	}
	for _, part := range path[2:] {
		if part.key != "hidden_effect" {
			return false
		}
	}
	return true
}

var passengerSaveSeq = append([]string{"id"}, entitySaveSeq...)

var entitySaveSeq = []string{
	"Pos", "Motion", "Rotation", "fall_distance", "Fire", "Air",
	"OnGround", "Invulnerable", "PortalCooldown",
	"current_impulse_context_reset_grace_time", "UUID", "Tags",
	"CustomName", "Silent", "NoGravity", "Health", "HurtTime", "DeathTime",
	"AbsorptionAmount", "attributes", "active_effects", "Brain",
	"FallFlying", "PersistenceRequired", "CanPickUpLoot",
	"LeftHanded", "NoAI", "equipment", "Age", "ForcedAge",
	"InLove", "LoveCause", "AgeLocked", "CollarColor", "variant", "anger_end_time", "angry_at",
	"sound_variant", "type",
	"PatrolLeader", "drop_chances", "IsBaby",
	"IsImmuneToZombification", "TimeInOverworld", "CannotHunt", "Inventory",
	"home_radius", "home_pos", "Wave", "CanJoinRaid", "RaidId",
	"Passengers",
	"powered", "Fuse", "ExplosionRadius", "ignited", "ExplosionPower",
	"Variant", "RabbitType", "MoreCarrotTicks", "FromBucket",
	"Trusted", "Sleeping", "Sitting", "Crouching",
	"MainGene", "HiddenGene",
	"IsScreamingGoat", "HasLeftHorn", "HasRightHorn",
	"Tame", "Owner",
	"hive_pos", "flower_pos", "HasNectar", "HasStung",
	"TicksSincePollination", "CannotEnterHiveTicks",
	"CropsGrownSincePollination", "DespawnDelay",
}

// A skeleton saves a signed timer even when inactive. Only -1 is
// the sentinel. The client sees the flag, not changes to the count.
func (e *Entity) loadStrayTimer(raw any) {
	ticks, ok := numericNBTElement[int32](raw)
	active := ok && ticks != -1
	if e.FreezeConv != active {
		e.MetaDirty = true
	}
	e.FreezeConv = active
	e.ConversionTime = ticks
}

// overworldZombifyTypes are the mc-side types declaring the
// IsImmuneToZombification/TimeInOverworld save keys.
var overworldZombifyTypes = map[string]bool{
	"piglin": true, "piglin_brute": true, "hoglin": true,
}

// Immunity is a numeric byte flag. TimeInOverworld is a signed int,
// independent of immunity until the next effective AI step.
func loadZombificationFields(e *Entity, immune, elapsed any) {
	flag, _ := numericNBTElement[byte](immune)
	e.ImmuneToZombification = flag != 0
	e.TimeInOverworld, _ = numericNBTElement[int32](elapsed)
}

// patrollingTypes are PatrollingMonster's mc-side summonable types —
// the PatrolLeader save key only exists on that hierarchy.
var patrollingTypes = map[string]bool{
	"pillager": true, "vindicator": true, "evoker": true,
	"illusioner": true, "witch": true, "ravager": true,
}

func hasTamableOwner(name string) bool {
	return name == "wolf" || name == "cat" || name == "parrot" || nautilusMount(name)
}

// tamableWildHealth is re-asserted by untamed wolf loading after Health
// was read against the packed attributes. A valid Owner retains the loaded
// base; active taming side effects are separate from loading a reference.
var tamableWildHealth = map[string]float64{
	"wolf": 8,
}

// entitySaveExtras are the per-type save fields beyond the shared
// living-mob set, measured per summoned entity. Types without an entry
// emit the shared fields only.
var entitySaveExtras = map[string]map[string]any{
	// The minecart variants' addAdditionalSaveData fields — the
	// shared FlippedRotation/HasTicked pair rides the isMinecartName
	// emit in entitySaveMap.
	"chest_minecart": {
		"Items": nbt.List{Elem: nbt.TagCompound},
	},
	"hopper_minecart": {
		"Enabled": int8(1),
		"Items":   nbt.List{Elem: nbt.TagCompound},
	},
	"furnace_minecart": {
		"Fuel":  int16(0),
		"PushX": float64(0),
		"PushZ": float64(0),
	},
	"tnt_minecart": {
		"fuse": int32(-1),
	},
	"command_block_minecart": {
		"Command":             "",
		"SuccessCount":        int32(0),
		"UpdateLastExecution": int8(1),
		"TrackOutput":         int8(1),
	},
	"spawner_minecart": {
		"Delay":               int16(20),
		"MinSpawnDelay":       int16(200),
		"MaxSpawnDelay":       int16(800),
		"SpawnCount":          int16(4),
		"MaxNearbyEntities":   int16(6),
		"RequiredPlayerRange": int16(16),
		"SpawnRange":          int16(4),
		"SpawnPotentials": nbt.List{Elem: nbt.TagCompound, Items: []any{
			map[string]any{"data": map[string]any{"entity": map[string]any{}}, "weight": int32(1)},
		}},
	},
	"pig": {
		"Brain": map[string]any{"memories": map[string]any{}},
	},
}

// neutralAngryTypes are vanilla's NeutralMob implementors — the
// types whose save carries anger_end_time/angry_at (measured: piglin,
// hoglin and zoglin do NOT emit them).
var neutralAngryTypes = map[string]bool{
	"zombified_piglin": true,
	"bee":              true,
	"enderman":         true,
	"wolf":             true,
	"polar_bear":       true,
	"iron_golem":       true,
}

// orStr returns s when set, else def — for variant fields whose
// defined default applies when the summon NBT left the key out.
func orStr(s, def string) string {
	if s != "" {
		return s
	}
	return def
}

// nbtBool renders a bool as vanilla's byte tag.
func nbtBool(v bool) int8 {
	if v {
		return 1
	}
	return 0
}

// applyEntitySave writes a /data-edited save map back onto the entity
// the way Entity.load reads it: fields absent from the map revert to
// their defaults, unknown keys are kept in ExtraNBT, and the metadata
// entries whose value changed resync as a dirty set_entity_data pack
// plus the movement_speed update_attributes vanilla emits on every
// mutation.
func (s *Server) applyEntitySave(e *Entity, save map[string]any) {
	e.knownSpeedInit = false // Entity.load reapplies position before the next base-tick sample.
	prevHealth, prevName, prevNoAI := e.Health, e.CustomName, e.NoAI
	prevComponent, prevNameVisible := e.CustomNameComp, e.CustomNameVisible
	prevOrbValue := e.OrbValue
	prevSheared, prevColor := e.Sheared, e.Color
	prevPumpkin := e.Pumpkin
	prevBaby := e.Baby
	prevArmorFlags := encodeArmorStandFlags(e)
	prevSharedFlags := e.livingFlags
	if e.crystal != nil {
		// The crystal's data rides its own dirty flush.
		applyCrystalSave(e, save, false)
	}
	if e.dragon != nil {
		// EnderDragon.readAdditionalSaveData's DragonPhase: setPhase.
		if v, ok := nbtInt32(save["DragonPhase"]); ok {
			p := int(v)
			if p < 0 || p >= phaseCount {
				p = phaseHoldingPattern
			}
			s.dragonSetPhase(e, p)
		}
	}
	name, _ := EntityTypeName(e.Type)
	if name == "fireball" || name == "ghast" {
		e.ExplosionPower = savedFireballPower(save["ExplosionPower"])
	}
	if name == "allay" {
		eligible := e.DupCooldown <= 0
		e.DupCooldown = int64(nbtNumberOr(save["DuplicationCooldown"], 0))
		e.MetaDirty = e.MetaDirty || eligible != (e.DupCooldown <= 0)
		e.loadAllaySavedFields(save)
	}
	if name == "bee" {
		hive, _ := save["hive_pos"].([]int32)
		e.BeeHivePos, e.BeeHivePosSet = [3]int32{}, len(hive) == 3
		if e.BeeHivePosSet {
			e.BeeHivePos = [3]int32(hive)
		}
		flower, _ := save["flower_pos"].([]int32)
		e.BeeFlowerPos, e.BeeFlowerPosSet = [3]int32{}, len(flower) == 3
		if e.BeeFlowerPosSet {
			e.BeeFlowerPos = [3]int32(flower)
		}
	}
	if name == "creeper" {
		// Changing the limit leaves the already elapsed swell intact.
		e.MaxSwell = int32(itemSavedShort(save["Fuse"], 30))
		e.BlastPower = int32(int8(itemSavedShort(save["ExplosionRadius"], 3)))
		e.Powered = nbtTruth(save["powered"])
		// Native read latches true ignition; false/absence does not defuse.
		if nbtTruth(save["ignited"]) {
			e.Ignited = true
		}
	}

	if name == "armor_stand" {
		armorStandLoadFields(e, save)
	}
	if name == "experience_orb" {
		loadOrbSavedFields(e, save)
	}
	if name == "area_effect_cloud" {
		e.CloudDurationOnUse, _ = nbtInt32(save["DurationOnUse"])
	}
	if name == "tnt" {
		e.loadPrimedTNT(save)
	}
	if name == "firework_rocket" {
		wasAngled := e.ShotAtAngle
		s.loadRocketFields(e, save)
		e.rocketAngleDirty = e.rocketAngleDirty || wasAngled != e.ShotAtAngle
	}
	if name == "item" {
		e.Item = savedEntityStack(save["Item"])
		e.ItemHP = int32(itemSavedShort(save["Health"], 5))
		applyItemTouchSave(e, save)
	}
	// attributes:[{id,base,modifiers?}] — AttributeInstance.apply
	// writes baseValue directly (no clamp, no dirty) and replaces the
	// permanent modifier set outright; each entry also creates the
	// instance, so it joins the touched set.
	if isCubeMob(name) {
		loadCubeFields(e, name, save["Size"], save["wasOnGround"])
		if name == "sulfur_cube" {
			loadSulfurFields(e, save["pickup_timer"], save["fuse"], save["from_bucket"])
		}
	}
	applyPackedAttrs(e, save["attributes"])
	if e.Living {
		e.wpIcon = readWaypointIcon(save["locator_bar_icon"])
	}
	if e.Living || shaftType(e.Type) || name == "experience_orb" {
		frozen, _ := numericNBTElement[int32](save["TicksFrozen"])
		if frozen != e.TicksFrozen {
			e.TicksFrozen = frozen
			e.MetaDirty = true
		}
	}
	if e.Living || name == "experience_orb" {
		e.FireTicks = int32(itemSavedShort(save["Fire"], 0))
	}
	if e.Living {
		e.HurtTime = itemSavedShort(save["HurtTime"], 0)
		e.deathTicks = int32(itemSavedShort(save["DeathTime"], 0))
		e.Effects = mobEffectsFromNBT(save["active_effects"], s.clock.count)
		e.glowTag = int8(itemSavedShort(save["Glowing"], 0)) != 0
		e.syncMobGlow()
		e.MetaDirty = true
		e.AttrDirty = true
	}
	if isCubeMob(name) {
		e.MaxHealth = effectiveMobAttributeMaxHealth(e)
		e.Health = e.MaxHealth
		if v, ok := nbtFloat(save["Health"]); ok {
			e.Health = max(float32(0), min(v, e.MaxHealth))
		}
	} else if v, ok := nbtFloat(save["Health"]); ok && name != "experience_orb" && name != "item" {
		// setHealth clamps to [0, getMaxHealth] — the attribute's
		// effective value — so a merged {Health:0f} marks the mob
		// dead and {Health:100f} lands at max, not over it.
		max := attrValue(mobAttrBase(e, "max_health"), e.AttrMods["max_health"])
		e.Health = v
		if e.Health > float32(max) {
			e.Health = float32(max)
		}
		if e.Health < 0 {
			e.Health = 0
		}
	} else if e.Living {
		// Absent Health on a living entity defaults to
		// getMaxHealth() — LivingEntity.load's getFloatOr — while
		// non-living entities carry no health semantic at all.
		e.Health = float32(attrValue(mobAttrBase(e, "max_health"), e.AttrMods["max_health"]))
	}
	if name == "wolf" || name == "cat" {
		e.loadCollar(save["CollarColor"])
	}
	if hasTamableOwner(name) {
		owner, present := s.tamableOwner(save["Owner"])
		s.assignTamableOwner(e, owner, present)
	}
	e.finishTamableHealthLoad(name)
	if v, ok := save["CustomName"]; ok && v != nil {
		var cs string
		var comp bool
		if s, ok2 := v.(string); ok2 {
			// ComponentSerialization's CODEC decodes STRING tags
			// through Component.literal — the contents stay raw
			// text, never re-parsed as component JSON.
			if s == "" {
				cs, comp = emptyStoredComponent, true
			} else {
				cs = s
			}
		} else if _, isMap := v.(map[string]any); isMap {
			// Structured components use lossless SNBT, including text
			// that would otherwise parse as a number or boolean. Entity
			// loading keeps the measured partial result of invalid styles.
			cs = componentSNBT(entityComponentPartialStyles(v))
			comp = true
		} else if _, isList := v.(nbt.List); isList {
			cs = componentSNBT(entityComponentPartialStyles(v))
			comp = true
		} else {
			// A number/bool tag fails the codec — read() hands back
			// empty and setCustomName(null) clears the name.
			cs = ""
		}
		// Keep the existing string when the name is unchanged —
		// SNBT and JSON notations of one component must not dirty
		// the metadata channel.
		if !storedComponentEqual(cs, comp, e.CustomName, e.CustomNameComp) {
			e.CustomName = cs
			e.CustomNameComp = comp
		}
	} else {
		e.CustomName = ""
		e.CustomNameComp = false
	}
	// A boat ignores Mob.NoAI. Index 15 is not a boat metadata entry.
	boat := isBoatEntityName(name)
	cart := isMinecartName(name)
	e.NoAI = !boat && !cart && name != "armor_stand" && nbtTruth(save["NoAI"])
	e.CanPickUpLoot = name != "armor_stand" && nbtTruth(save["CanPickUpLoot"])
	e.loadLivingEquipment(save["equipment"])
	loadMobDropChances(e, save["drop_chances"])
	if overworldZombifyTypes[name] {
		loadZombificationFields(e, save["IsImmuneToZombification"], save["TimeInOverworld"])
	}
	if name == "piglin" {
		e.loadPiglinInventory(save["CannotHunt"], save["Inventory"])
	}
	if patrollingTypes[name] {
		loadPatrolFields(e, save["PatrolLeader"], save["Patrolling"], save["patrol_target"])
	}
	e.PersistenceRequired = name != "armor_stand" && nbtTruth(save["PersistenceRequired"])
	e.Invulnerable = nbtTruth(save["Invulnerable"])
	e.CustomNameVisible = nbtTruth(save["CustomNameVisible"])
	if zombieTypes[name] {
		e.CanBreakDoors = nbtTruth(save["CanBreakDoors"])
		if iv, ok := nbtInt32(save["InWaterTime"]); ok {
			e.inWaterTime = iv
		}
		// DrownedConversionTime restarts the countdown via
		// startUnderWaterConversion; -1 clears the flag.
		if iv, ok := nbtInt32(save["DrownedConversionTime"]); ok {
			if iv != -1 {
				// Vanilla's entityData.set marks dirty only on an
				// actual change — restarting the countdown alone
				// does not resend the converting flag.
				if !e.WaterConv {
					e.MetaDirty = true
				}
				e.WaterConv = true
				e.ConversionTime = iv
			} else {
				if e.WaterConv {
					e.MetaDirty = true
				}
				e.WaterConv = false
			}
		}
	}
	if name == "skeleton" {
		e.loadStrayTimer(save["StrayConversionTime"])
	}
	// Mob.readAdditionalSaveData — getIntOr defaults homeRadius to
	// -1, so an absent/-1 key clears hasHome; a non-negative one
	// also reads the home_pos BlockPos (ZERO when absent).
	r, ok := nbtInt32(save["home_radius"])
	if !ok {
		r = -1
	}
	e.HasHome = r != -1
	e.HomeRadius = r
	if r >= 0 {
		if pos, ok := nbtIntVec3(save["home_pos"]); ok {
			e.HomePos = pos
		}
	}
	if pos, ok := nbtVec3(save["Pos"]); ok {
		if e.X != pos[0] || e.Y != pos[1] || e.Z != pos[2] {
			e.X, e.Y, e.Z = pos[0], pos[1], pos[2]
			s.entities.noteMobSection(e)
			e.PosDirty = true
			e.NeedsSync = true
		}
	}
	e.loadMotion(save["Motion"])
	// Missing and malformed rotation data reset a live entity to zero.
	rot, _ := loadedEntityRotation(save["Rotation"])
	e.Yaw, e.Pitch = rot[0], rot[1]
	if e.Living {
		e.HeadYaw, e.LookYaw = e.Yaw, e.Yaw
	}
	// Recheck movement against the tracker without forcing a
	// position delta when only the angles changed.
	e.NeedsSync = true
	e.Grounded = entityGroundFlag(save["OnGround"])
	e.FallDist, _ = nbtDouble(save["fall_distance"])
	silent := nbtTruth(save["Silent"])
	if (boat || cart || name == "tnt" || name == "firework_rocket") && silent != e.Silent {
		e.baseSilentDirty = true
	} else if e.Living && silent != e.Silent {
		e.MetaDirty = true
	}
	e.Silent = silent
	e.setNoGravity(nbtTruth(save["NoGravity"]))
	// Entity.load: portalCooldown and the living absorptionAmount
	// read straight ints/floats; fall_flying is a byte flag.
	if v, ok := nbtInt32(save["PortalCooldown"]); ok {
		e.PortalCooldown = v
	}
	// Entity.load reads the int16 air supply straight through.
	if v, ok := nbtInt32(save["Air"]); ok {
		e.AirSupply = int16(v)
	}
	if hurtingProjectileTypes[name] {
		e.AccelPower = projectilePower(save["acceleration_power"])
	}
	if usesProjectileFlight(name) {
		s.loadProjectileFlight(e, save)
	}
	if v, ok := nbtFloat(save["AbsorptionAmount"]); ok {
		e.AbsorptionAmount = float32(v)
	}
	e.FallFlying = nbtTruth(save["FallFlying"])
	// Sheep.readAdditionalSaveData: Sheared + Color — both pack into
	// the wool byte (low nibble dye id, 0x10 sheared).
	if name == "sheep" {
		if v, ok := save["Sheared"]; ok {
			e.Sheared = nbtTruth(v)
		}
		if v, ok := save["Color"]; ok {
			if ci, ok2 := nbtInt32(v); ok2 {
				e.Color = int8(ci) & 15
			}
		}
	}
	if name == "snow_golem" {
		// SnowGolem.readAdditionalSaveData: absent Pumpkin reads
		// as the default (true).
		if v, ok := save["Pumpkin"]; ok {
			e.Pumpkin = nbtTruth(v)
		} else {
			e.Pumpkin = true
		}
	}
	if name == "bogged" {
		if v, ok := save["sheared"]; ok {
			e.Sheared = nbtTruth(v)
		}
	}
	// EnderMan.readAdditionalSaveData: carriedBlockState via the
	// BlockState codec — a missing or air entry reads as the
	// empty Optional.
	if name == "enderman" {
		if v, ok := save["carriedBlockState"]; ok {
			if mv, ok2 := v.(map[string]any); ok2 {
				if nm, ok3 := mv["Name"].(string); ok3 {
					if cn := strings.TrimPrefix(nm, "minecraft:"); cn != "air" {
						e.EnderCarryName = cn
						if pv, ok4 := mv["Properties"].(map[string]any); ok4 {
							props := map[string]string{}
							for pk, pv2 := range pv {
								if ps, ok5 := pv2.(string); ok5 {
									props[pk] = ps
								}
							}
							e.EnderCarryProps = props
						}
					}
				}
			}
		}
	}
	if name == "mooshroom" {
		if v, ok := save["Type"]; ok {
			if s, ok2 := v.(string); ok2 && s == "brown" {
				e.MooshroomVariant = 1
			}
		}
		if v, ok := save["stew_effects"]; ok {
			if lst, ok2 := v.([]any); ok2 {
				var effs []string
				for _, it := range lst {
					if c, ok3 := it.(map[string]any); ok3 {
						id, _ := c["id"].(string)
						dur, _ := nbtInt32(c["duration"])
						effs = append(effs, strings.TrimPrefix(id, "minecraft:")+":"+strconv.Itoa(int(dur)))
					}
				}
				e.StewEffects = strings.Join(effs, ",")
			}
		}
	}
	// AgeableMob.readAdditionalSaveData: the age triple lands on
	// the live fields — baseTick then counts a positive Age down
	// (breeding cooldown) or a negative one up toward grown.
	if ageableTypes[name] {
		if v, ok := nbtFloat(save["Age"]); ok {
			e.Age = loadedMobAge(name, int32(v))
			// setBabyDirty only when the baby flag actually flips —
			// the save always carries Age, so an unconditional mark
			// would resend the non-default pack on every /data op.
			if baby := e.Age < 0; baby != e.Baby {
				e.Baby = baby
				if name == "sulfur_cube" && !baby {
					growSulfurCube(e)
				}
				e.MetaDirty = true
			}
		}
		if v, ok := nbtFloat(save["ForcedAge"]); ok {
			e.ForcedAge = int32(v)
		}
		if al := nbtTruth(save["AgeLocked"]); al != e.AgeLocked {
			e.AgeLocked = al
			e.MetaDirty = true
		}
	} else if name == "tadpole" {
		if v, ok := nbtInt32(save["Age"]); ok {
			e.Age = v
		}
		if al := nbtTruth(save["AgeLocked"]); al != e.AgeLocked {
			e.AgeLocked = al
			e.MetaDirty = true
		}
	}
	if animalTypes[name] {
		e.InLove = animalLoveTime(save["InLove"])
		e.loveCause, e.hasLoveCause = animalLoveCause(save["LoveCause"])
	}
	// AbstractHorse.readAdditionalSaveData: Tame flips the
	// DATA_ID_FLAGS byte; AbstractChestedHorse's ChestedHorse flag
	// swaps the inventory in; the llama family's setStrength clamps
	// [1,5] and its Variant lands the enum id; Horse's Variant int is
	// the packed type|markings value.
	if mountScreenTypes[name] {
		// AbstractHorse.readAdditionalSaveData — each set latches
		// the DATA_ID_FLAGS byte dirty on a value change.
		if v, ok := save["Tame"]; ok {
			if t := nbtTruth(v); t != e.Tamed {
				e.Tamed = t
				e.MetaDirty = true
			}
		}
		if v, ok := save["Bred"]; ok {
			if t := nbtTruth(v); t != e.Bred {
				e.Bred = t
				e.MetaDirty = true
			}
		}
		if v, ok := save["EatingHaystack"]; ok {
			if t := nbtTruth(v); t != e.EatingHaystack {
				e.EatingHaystack = t
				e.MetaDirty = true
			}
		}
		if v, ok := nbtInt32(save["Temper"]); ok {
			e.Temper = v
		}
		// Owner is an EntityReference — a stored [I;4] uuid with no
		// wire slot of its own.
		s.loadMountOwner(e, save["Owner"])
	}
	if llamaDecorTypes[name] {
		loadLlamaTraits(e, func(key string) any { return save[key] })
	}
	if chestedMountTypes[name] {
		chest := nbtTruth(save["ChestedHorse"])
		if chest != e.HasChest {
			e.HasChest = chest
			e.MetaDirty = true
		}
		loadMountCargo(e, save["Items"])
	}
	if name == "trader_llama" || name == "wandering_trader" {
		// readAdditionalSaveData — the trader-family countdown.
		if v, ok := nbtInt32(save["DespawnDelay"]); ok {
			e.DespawnDelay = v
		}
	}
	if name == "villager" || name == "wandering_trader" {
		loadMerchant(e, name, func(key string) any { return save[key] })
	}
	loadAnimalTraits(e, name, func(key string) any { return save[key] })
	if hasTamableOwner(name) {
		sitting := nbtTruth(save["Sitting"])
		if e.SittingPose != sitting {
			e.MetaDirty = true
		}
		// Loading sets both the ordered state and the visible pose. Deleting
		// Sitting resets them independently of an owner change.
		e.Sitting, e.SittingPose = sitting, sitting
	}
	if name == "fox" {
		if v, ok := save["Type"]; ok {
			if s, ok2 := v.(string); ok2 {
				nv := int32(0)
				if s == "snow" {
					nv = 1
				}
				if nv != e.Variant {
					e.Variant = nv
					e.MetaDirty = true
				}
			}
		}
		if v, ok := save["Sleeping"]; ok {
			if b := nbtTruth(v); b != e.Sleeping {
				e.Sleeping = b
				e.MetaDirty = true
			}
		}
		if v, ok := save["Sitting"]; ok {
			if b := nbtTruth(v); b != e.Sitting {
				e.Sitting = b
				e.MetaDirty = true
			}
		}
		if v, ok := save["Crouching"]; ok {
			if b := nbtTruth(v); b != e.Crouching {
				e.Crouching = b
				e.MetaDirty = true
			}
		}
		if v, ok := save["Trusted"]; ok {
			// clearTrusted + addTrustedEntity: each entityData.set
			// latches dirty only when the written value differs from
			// the slot's value at that moment — a merge carrying the
			// entity's own uuids leaves both slots clean.
			dirty := [2]bool{}
			for i := 0; i < 2 && i < len(e.FoxTrusted); i++ {
				dirty[i] = true // clearTrusted: present → empty
			}
			var nts [][16]byte
			if l, isL := v.(nbt.List); isL {
				for _, it := range l.Items {
					if u, ok2 := foxTrustedUUID(it); ok2 {
						if len(nts) == 0 {
							nts = [][16]byte{u}
							dirty[0] = true
						} else if len(nts) == 1 {
							nts = append(nts, u)
							dirty[1] = true
						} else {
							if nts[1] != u {
								dirty[1] = true
							}
							nts[1] = u
						}
					}
				}
			}
			if dirty[0] || dirty[1] {
				e.FoxTrusted = nts
				e.foxDirty = dirty
				e.MetaDirty = true
			}
		}
	}
	// Camel.readAdditionalSaveData: LastPoseTick<0 also poses the
	// camel SITTING — the pose diff emits idx6 alongside.
	if name == "camel" || name == "camel_husk" {
		if v, ok := save["LastPoseTick"]; ok {
			var lt int64
			switch n := v.(type) {
			case int64:
				lt = n
			case int32:
				lt = int64(n)
			case int16:
				lt = int64(n)
			case int8:
				lt = int64(n)
			case float64:
				lt = int64(n)
			case float32:
				lt = int64(n)
			}
			if lt < 0 && e.Pose != 10 {
				e.Pose = 10
				e.MetaDirty = true
			}
			if lt != e.LastPoseTick {
				e.LastPoseTick = lt
				e.MetaDirty = true
			}
		}
	}
	// Raider.readAdditionalSaveData: Wave int, CanJoinRaid bool,
	// and RaidId re-joins the raid when it still exists.
	if raidRaiderType(name) {
		if w, ok := nbtInt32(save["Wave"]); ok {
			e.Wave = w
		}
		e.CanJoinRaid = nbtTruth(save["CanJoinRaid"])
		if rid, ok := nbtInt32(save["RaidId"]); ok {
			if d := s.dimensionByName(e.Dim); d != nil {
				if r := d.raids[int(rid)]; r != nil {
					e.Raid = r
					r.raiders[e.ID] = true
				}
			}
		}
	}

	known := map[string]bool{
		"AbsorptionAmount": true, "Air": true, "CanPickUpLoot": true, "active_effects": true, "drop_chances": true,
		"PatrolLeader": true, "Patrolling": true, "patrol_target": true,
		"CustomName": true, "DeathTime": true, "FallFlying": true,
		"Fire": true, "Health": true, "HurtTime": true, "Glowing": e.Living,
		"Invulnerable": true, "LeftHanded": true, "Motion": true,
		"NoAI": true, "OnGround": true, "PersistenceRequired": true,
		"PortalCooldown": true, "Pos": true, "Rotation": true,
		"acceleration_power": true,
		"UUID":               true, "current_impulse_context_reset_grace_time": true,
		"fall_distance": true, "id": true, "equipment": true,
		"attributes": true, "locator_bar_icon": e.Living, "home_radius": true, "home_pos": true,
		"NoGravity": true, "Silent": true, "Wave": true,
		"CanJoinRaid": true, "RaidId": true,
		"Sheared": true, "Color": true, "Pumpkin": true,
		"Type": true, "stew_effects": true,
		"sheared": true, "CustomNameVisible": true,
		"CanBreakDoors": true, "InWaterTime": true,
		"DrownedConversionTime": true, "anger_end_time": true,
		"Brain": true, "Inventory": true, "CannotHunt": true,
		"IsBaby": true, "IsImmuneToZombification": true,
		"TimeInOverworld": true, "StrayConversionTime": true,
		"TicksFrozen": true,
		"Age":         true, "ForcedAge": true, "AgeLocked": true, "InLove": true, "LoveCause": true,
		"Variant": true, "RabbitType": true, "MoreCarrotTicks": true,
		"FromBucket": true, "PuffState": true, "Trusted": true, "Sleeping": true,
		"Sitting": true, "Crouching": true,
		"MainGene": true, "HiddenGene": true,
		"IsScreamingGoat": true, "HasLeftHorn": true, "HasRightHorn": true,
		"variant": true, "sound_variant": true, "type": true,
		"CollarColor": true,
		"Tame":        true, "ChestedHorse": true, "Strength": true,
		"angry_at": true, "AngerTime": true,
		"HasNectar": true, "HasStung": true,
		"TicksSincePollination": true, "CannotEnterHiveTicks": true,
		"CropsGrownSincePollination": true,
		"hive_pos":                   true, "flower_pos": true,
	}
	if name == "tnt" {
		for _, key := range []string{"fuse", "block_state", "explosion_power", "owner", "Fuse", "ExplosionPower", "Owner"} {
			known[key] = true
		}
	}
	if name == "item" {
		// Raw input cannot override the decoded stack, ticking delay
		// or resolved UUIDs when this drop is read or saved again.
		known["Item"], known["Age"], known["PickupDelay"] = true, true, true
		known["Owner"], known["Thrower"] = true, true
	}
	if usesProjectileFlight(name) {
		known["Item"], known["item"] = true, true
		known["Owner"], known["LeftOwner"], known["HasBeenShot"] = true, true, true
		if shaftType(e.Type) {
			// A raw command value would shadow the saved byte or
			// double, and could hide a trident's next impact.
			known["PierceLevel"], known["damage"] = true, true
			if name == "spectral_arrow" {
				known["Duration"] = true
			}
			if name == "trident" {
				known["DealtDamage"] = true
			}
		}
		if name == "wither_skull" {
			known["dangerous"] = true
		}
	}
	if name == "firework_rocket" {
		for _, key := range []string{"Life", "LifeTime", "ShotAtAngle", "FireworksItem", "HasBeenShot", "LeftOwner", "Owner"} {
			known[key] = true
		}
	}
	if chestedMountTypes[name] {
		known["Items"] = true
	}
	if e.Living {
		// Pets and equines write only the parsed UUID. Other living
		// entities discard this field, even after a successful edit.
		known["Owner"] = true
	}
	if extra, ok := entitySaveExtras[name]; ok {
		for k := range extra {
			known[k] = true
		}
	}
	if name == "allay" {
		known["DuplicationCooldown"], known["listener"] = true, true
	}
	if name == "armor_stand" {
		for _, k := range []string{"Small", "ShowArms", "DisabledSlots", "Marker", "Invisible", "NoBasePlate", "Pose"} {
			known[k] = true
		}
	}
	if isCubeMob(name) {
		known["Size"], known["wasOnGround"] = true, true
		if name == "sulfur_cube" {
			known["fuse"], known["from_bucket"], known["pickup_timer"] = true, true, true
		}
	}
	if name == "experience_orb" {
		known["Value"], known["Count"] = true, true
	}
	if cart || boat {
		known["DisplayState"], known["DisplayOffset"] = true, true
	}
	if name == "bat" {
		known["BatFlags"] = true
	}
	if name == "creeper" {
		known["ExplosionRadius"] = true
	}
	if name == "fireball" || name == "ghast" {
		known["ExplosionPower"], known["explosion_power"] = true, true
	}
	if name == "area_effect_cloud" {
		known["DurationOnUse"] = true
	}
	if name == "creeper" {
		known["Fuse"] = true
		known["powered"], known["ignited"] = true, true
	}
	if name == "villager" || name == "wandering_trader" {
		known["Offers"] = true
	}
	if name == "villager" {
		known["VillagerData"], known["VillagerDataFinalized"], known["Xp"] = true, true, true
		known["Gossips"], known["LastGossipDecay"] = true, true
	}
	extras := map[string]any{}
	for k, v := range save {
		if !known[k] {
			extras[k] = v
		}
	}
	e.ExtraNBT = extras
	if _, present := extras["Tags"]; present {
		applySummonTags(e, extras["Tags"])
	}
	if name == "command_block_minecart" {
		commandMinecartLoad(e, save)
	}
	vehicleLoadFields(e, name, save)
	s.vehicleCargoReload(e)

	if isCubeMob(name) {
		// Age, health and size are one tracker change. Leave them on
		// the normal dirty path so a frozen frame can deliver them
		// together before a baby grows on the next world tick.
		e.MetaDirty = true
		e.dataSyncAttrs = true
		e.dataSyncTick = s.gameTime()
		return
	}

	// Dirty pack: only the entries whose tracked value moved, like
	// SynchedEntityData.packDirty() after Entity.load. The emitted
	// fields stamp e.metaSent so the MetaDirty flush's diff never
	// resends them as a second packet.
	e.ensureMetaInit()
	var b protocol.Buffer
	if name == "armor_stand" && (prevSharedFlags != e.livingFlags || prevArmorFlags != encodeArmorStandFlags(e)) {
		// Tracker order combines visibility, baseplate and limb edits.
		e.MetaDirty = true
	}
	if cart || boat || name == "tnt" {
		if prevName != e.CustomName || prevComponent != e.CustomNameComp {
			e.baseNameDirty = true
		}
		if prevNameVisible != e.CustomNameVisible {
			e.baseNameVisibleDirty = true
		}
		if name == "tnt" {
			return
		}
	} else if prevName != e.CustomName {
		if e.witherBar != nil {
			s.sendWitherBar(e, 3, entityDisplayName(e).content())
		}
		b.Byte(2)
		b.Byte(6) // optional component serializer
		if e.CustomName == "" {
			b.Byte(0)
		} else {
			b.Byte(1)
			writeComponentTag(&b, e.CustomName, e.CustomNameComp)
		}
		e.metaSent.name = e.CustomName
	}
	if prevHealth != e.Health {
		b.Byte(9)
		b.Byte(3)
		b.Float(e.Health)
		e.metaSent.health = e.Health
	}
	if (prevSheared != e.Sheared || prevColor != e.Color) && name == "sheep" {
		b.Byte(18)
		b.Byte(0)
		v := byte(e.Color & 15)
		if e.Sheared {
			v |= 0x10
		}
		b.Byte(v)
		e.metaSent.sheared = e.Sheared
		e.metaSent.color = e.Color
	}
	if prevPumpkin != e.Pumpkin && name == "snow_golem" {
		b.Byte(16)
		b.Byte(0)
		v := byte(0)
		if e.Pumpkin {
			v = 1
		}
		b.Byte(v)
		e.metaSent.pumpkin = e.Pumpkin
	}
	if prevSheared != e.Sheared && name == "bogged" {
		// Bogged's DATA_SHEARED sits at index 16 as a boolean.
		b.Byte(16)
		b.Byte(8) // type: boolean
		v := byte(0)
		if e.Sheared {
			v = 1
		}
		b.Byte(v)
		e.metaSent.sheared = e.Sheared
	}
	if prevBaby != e.Baby && packsBabyAt16(name) {
		b.Byte(16)
		b.Byte(8) // type: boolean
		b.Bool(e.Baby)
		e.metaSent.baby = e.Baby
	}
	if prevNoAI != e.NoAI {
		// The tracker is still running under /tick freeze, even though
		// the next world tick may be arbitrarily far in the future.
		e.MetaDirty = true
	}
	if name == "firework_rocket" {
		b.Raw(rocketMetadata(e, false, e.rocketAngleDirty))
		e.dataSync = b.Bytes()
		e.dataSyncTick = s.gameTime()
		return
	}
	if name == "item" || projectileItemName(name) != "" {
		// An item load replaces the stack even for edits that only
		// touch its age or velocity. The tracker can flush the stack
		// on this frame, before the next physics step.
		if !e.Item.Empty() {
			b.Raw(encodeItemMetadata(e.Item))
			e.dataSync = b.Bytes()
			e.dataSyncTick = s.gameTime()
		}
		return
	}
	if name == "experience_orb" && prevOrbValue != e.OrbValue {
		b.Byte(8)
		b.Byte(1)
		b.VarInt(e.OrbValue)
	}
	if body := b.Bytes(); len(body) > 0 {
		e.dataSync = append(body, 0xFF)
	}
	e.dataSyncTick = s.dataSyncReadyTick()
	if cart && s.clock.isFrozen() {
		e.dataSyncTick = s.gameTime()
	}
	e.dataSyncAttrs = true
}

// Integer tags keep their low byte. Floating tags floor before
// narrowing, with the same saturation as a saved item timer.
func savedFireballPower(value any) int8 {
	return int8(itemSavedShort(value, 1))
}

// Numeric tags keep their original precision, including explicit zero.
// A missing or nonnumeric value restores the normal acceleration.
func projectilePower(value any) float64 {
	if n, ok := nbtDouble(value); ok {
		return n
	}
	return .1
}

// Saved motion is a numeric triple. Ignore trailing entries and reset
// missing or malformed vectors. The speed limit applies per axis.
func (e *Entity) loadMotion(raw any) {
	v, _ := nbtNumericTriple(raw)
	for i, n := range v {
		if math.IsNaN(n) || math.Abs(n) > 10 {
			v[i] = 0
		}
	}
	e.MotionX, e.MotionY, e.MotionZ = v[0], v[1], v[2]
}

// A numeric vector accepts lists and the three primitive arrays.
// Invalid components discard the vector. Ignore trailing elements.
func nbtVectorItem(raw any, i int) any {
	switch a := raw.(type) {
	case nbt.List:
		if len(a.Items) > i {
			return nbtListItem(a.Items[i])
		}
	case []byte:
		if len(a) > i {
			return int8(a[i])
		}
	case []int32:
		if len(a) > i {
			return a[i]
		}
	case []int64:
		if len(a) > i {
			return a[i]
		}
	}
	return nil
}

func nbtNumericTriple(raw any) ([3]float64, bool) {
	var v [3]float64
	for i := range v {
		n, ok := nbtDouble(nbtVectorItem(raw, i))
		if !ok {
			return [3]float64{}, false
		}
		v[i] = n
	}
	return v, true
}

// nbtVec3 reads a double list of at least three elements (Pos,
// Motion) — a longer list applies its first three like vanilla's
// load, which reads the head triple and resaves it.
func nbtVec3(v any) ([3]float64, bool) {
	l, ok := v.(nbt.List)
	if !ok || len(l.Items) < 3 {
		return [3]float64{}, false
	}
	var out [3]float64
	for i := range out {
		f, ok := l.Items[i].(float64)
		if !ok {
			return [3]float64{}, false
		}
		out[i] = f
	}
	return out, true
}

func nbtVec2f(v any) ([2]float32, bool) {
	x, a := nbtFloat(nbtVectorItem(v, 0))
	y, b := nbtFloat(nbtVectorItem(v, 1))
	if !a || !b {
		return [2]float32{}, false
	}
	return [2]float32{x, y}, true
}

// Narrow both axes to floats before wrapping them with signed
// remainder. Only then clamp the vertical angle at the poles.
func loadedEntityRotation(raw any) ([2]float32, bool) {
	v, ok := nbtVec2f(raw)
	if !ok {
		return [2]float32{}, false
	}
	v[0] = float32(math.Mod(float64(v[0]), 360))
	v[1] = float32(math.Mod(float64(v[1]), 360))
	v[1] = max(float32(-90), min(float32(90), v[1]))
	// The saved float tag uses one representation of zero.
	for i, x := range v {
		if x == 0 {
			v[i] = 0
		}
	}
	return v, true
}

func (e *Entity) readSummonRotation(tag *snbtTag) {
	if tag == nil {
		return
	}
	if a, ok := loadedEntityRotation(tag.fieldValue("Rotation")); ok {
		e.Yaw, e.Pitch = a[0], a[1]
		if e.Living {
			e.HeadYaw, e.LookYaw = e.Yaw, e.Yaw
		}
	}
}

// nbtFloat reads an NBT number as a float32.
func nbtFloat(v any) (float32, bool) {
	switch n := v.(type) {
	case float32:
		return n, true
	case float64:
		return float32(n), true
	case int8:
		return float32(n), true
	case int16:
		return float32(n), true
	case int32:
		return float32(n), true
	case int64:
		return float32(n), true
	}
	return 0, false
}

// Long codecs preserve integral NBT values. Floating point inputs truncate
// toward zero and saturate at the signed long limits.
func nbtCodecLong(value any) (int64, bool) {
	var f float64
	switch n := value.(type) {
	case int8:
		return int64(n), true
	case int16:
		return int64(n), true
	case int32:
		return int64(n), true
	case int64:
		return n, true
	case float32:
		f = float64(n)
	case float64:
		f = n
	default:
		return 0, false
	}
	if math.IsNaN(f) {
		return 0, true
	}
	if f >= float64(math.MaxInt64) {
		return math.MaxInt64, true
	}
	if f <= float64(math.MinInt64) {
		return math.MinInt64, true
	}
	return int64(f), true
}

// NBT numeric codecs narrow long values and truncate floating point
// numbers toward zero with Java's saturated int conversion.
func nbtCodecInt(value any) (int32, bool) {
	switch n := value.(type) {
	case float32:
		return nbtFloatInt(float64(n)), true
	case float64:
		return nbtFloatInt(n), true
	default:
		return nbtInt32(value)
	}
}
func nbtFloatInt(value float64) int32 {
	if math.IsNaN(value) {
		return 0
	}
	if value >= math.MaxInt32 {
		return math.MaxInt32
	}
	if value <= math.MinInt32 {
		return math.MinInt32
	}
	return int32(value)
}

// nbtInt32 reads an NBT number as an int32.
func nbtInt32(v any) (int32, bool) {
	switch n := v.(type) {
	case int8:
		return int32(n), true
	case int16:
		return int32(n), true
	case int32:
		return n, true
	case int64:
		return int32(n), true
	case float32:
		return int32(n), true
	case float64:
		return int32(n), true
	}
	return 0, false
}

// nbtIntVec3 reads an IntArray of at least three elements
// (BlockPos codec shape).
func nbtIntVec3(v any) (world.Pos, bool) {
	l, ok := v.([]int32)
	if !ok || len(l) < 3 {
		return world.Pos{}, false
	}
	return world.Pos{X: int(l[0]), Y: int(l[1]), Z: int(l[2])}, true
}

// Entity ground flags are byte-valued even when edited through a
// wider numeric tag. Floating values are floored before narrowing.
func entityGroundFlag(v any) bool {
	flag, _ := numericNBTElement[byte](v)
	return flag != 0
}

// nbtTruth reads a numeric/bool-ish NBT value as a flag.
func nbtTruth(v any) bool {
	switch n := v.(type) {
	case int8:
		return n != 0
	case int16:
		return n != 0
	case int32:
		return n != 0
	case bool:
		return n
	case string:
		return n == "true"
	}
	return false
}

// playerSaveMap is the modeled subset of the player save form: the
// position/motion block, health, food, xp and the shared entity flags.
// The full player save (inventory, abilities, recipes, ...) stays a
// gap — path gets and mutations resolve on the modeled fields.
func playerSaveMap(sess *Session, now int64, ents *Manager) map[string]any {
	return queryItemOrders(nil).playerSave(sess, now, ents)
}

func (o queryItemOrders) playerSave(sess *Session, now int64, ents *Manager) map[string]any {
	x, y, z, yaw, pitch, onGround := sess.Pos()
	// Measured Entity.saveWithoutId: mounted saved Pos centers X/Z on
	// the direct vehicle, while preserving the rider's actual Y.
	if ents != nil && sess.riding.Load() != 0 {
		if vehicle, ok := ents.Get(sess.riding.Load()); ok {
			x, z = vehicle.X, vehicle.Z
		}
	}
	motion := playerMotionForSave(sess, ents)
	u := sess.getUUID()
	m := map[string]any{
		"AbsorptionAmount":    sess.absorb,
		"Air":                 int16(sess.airSupply),
		"DeathTime":           sess.deathTicks,
		"Fire":                int16(sess.fireTicks),
		"Health":              sess.health,
		"HurtTime":            sess.hurtTicks,
		"Invulnerable":        nbtBool(sess.invulnerable),
		"Motion":              nbt.List{Elem: nbt.TagDouble, Items: []any{motion[0], motion[1], motion[2]}},
		"OnGround":            nbtBool(onGround),
		"PortalCooldown":      int32(sess.portalCooldownTicks),
		"Pos":                 nbt.List{Elem: nbt.TagDouble, Items: []any{x, y, z}},
		"Rotation":            nbt.List{Elem: nbt.TagFloat, Items: []any{yaw, pitch}},
		"SelectedItemSlot":    sess.held.Load(),
		"fall_distance":       sess.fallDistance,
		"foodExhaustionLevel": sess.exhaustion,
		"foodLevel":           sess.food,
		"foodSaturationLevel": sess.saturation,
		"foodTickTimer":       int32(sess.foodTickTimer),
		"XpLevel":             sess.xpLevel,
		"XpP":                 sess.xpProgress,
		"XpSeed":              sess.enchantSeed,
		"XpTotal":             sess.xpTotal,
		"UUID": []int32{
			int32(u[0])<<24 | int32(u[1])<<16 | int32(u[2])<<8 | int32(u[3]),
			int32(u[4])<<24 | int32(u[5])<<16 | int32(u[6])<<8 | int32(u[7]),
			int32(u[8])<<24 | int32(u[9])<<16 | int32(u[10])<<8 | int32(u[11]),
			int32(u[12])<<24 | int32(u[13])<<16 | int32(u[14])<<8 | int32(u[15]),
		},
	}
	// LivingEntity.save's TicksFrozen lives on the entity record —
	// the session's fluid work reads it back through entityID.
	if ents != nil {
		if eid := sess.entityID.Load(); eid != 0 {
			if e, ok := ents.Get(eid); ok {
				if e.TicksFrozen > 0 {
					m["TicksFrozen"] = e.TicksFrozen
				}
				if e.NoGravity {
					m["NoGravity"] = int8(1)
				}
			}
		}
	}
	// Entity.saveWithoutId includes the nonempty scoreboard-tag set for
	// players too. Native NBT predicates and /data share this save view.
	if tags := tagList(&dataEntity{sess: sess}); len(tags) > 0 {
		m["Tags"] = encodeEntityTags(tags)
	}
	// Player/ServerPlayer's unconditional keys: the version stamp,
	// dimension resource loc, and the always-on counters and flags.
	m["DataVersion"] = int32(4903)
	m["Dimension"] = sess.dimName()
	if respawn := sess.respawnPoint().saveNBT(); respawn != nil {
		m["respawn"] = respawn
	}
	if loc := sess.lastDeathLocation().saveNBT(); loc != nil {
		m["LastDeathLocation"] = loc
	}
	if sess.netherEntry != nil {
		m["entered_nether_pos"] = playerVec3NBT(*sess.netherEntry)
	}
	if sess.impulseImpact != nil {
		m["current_explosion_impact_pos"] = playerVec3NBT(*sess.impulseImpact)
	}
	m["FallFlying"] = nbtBool(sess.fallFlying)
	m["Score"] = sess.personalScore
	m["SleepTimer"] = int16(sess.sleepTicks.Load())
	if pos := sess.sleepingPositionNBT(); pos != nil {
		m["sleeping_pos"] = pos
	}
	m["seenCredits"] = boolByte(sess.seenCredits)
	mode := int32(sess.mode())
	m["playerGameType"] = mode
	if sess.prevGameMode >= 0 {
		m["previousPlayerGameType"] = sess.prevGameMode
	}
	m["current_impulse_context_reset_grace_time"] = sess.impulseGraceTicks
	m["spawn_extra_particles_on_fall"] = nbtBool(sess.extraFallParticles)
	m["abilities"] = playerAbilitiesNBT(mode, sess.flying, sess.playerFlyingSpeed(), sess.playerWalkingSpeed())
	m["warden_spawn_tracker"] = sess.wardenWarning.saveNBT()
	var book playerPersist
	book.captureRecipeBook(sess)
	m["recipeBook"] = book.recipeBookTag()
	// Player.save serializes every instantiated attribute — the full
	// supplier set — with base overrides and transient modifiers
	// folded in from the record (powder_snow frost, /attribute sets).
	m["attributes"] = playerAttrPack(sess, ents)
	sess.wpIcon.saveTo(m)
	// Equipment: the vanilla save compound carries the worn slots by
	// name — mainhand excepted, it serializes as SelectedItem — with
	// empty slots left out.
	sess.invMu.Lock()
	equip := map[string]any{}
	add := func(key string, st ItemStack) {
		if !st.Empty() {
			equip[key] = o.item(st, itemNBT(st))
		}
	}
	held := sess.inv[invSlotForHotbar(sess.held.Load())]
	add("offhand", sess.inv[slotOffhand])
	add("feet", sess.inv[slotArmorStart+3])
	add("legs", sess.inv[slotArmorStart+2])
	add("chest", sess.inv[slotArmorStart+1])
	add("head", sess.inv[slotArmorStart])
	add("body", sess.bodyArmor)
	add("saddle", sess.saddle)
	if len(equip) > 0 || !held.Empty() {
		m["equipment"] = equip
	}
	if !held.Empty() {
		m["SelectedItem"] = o.item(held, itemNBT(held))
	}
	m["Inventory"] = o.inventory(&sess.inv)
	// While mounted, Entity.saveWithoutId adds RootVehicle:
	// {Entity: the vehicle's full save — id included — Attach:
	// the vehicle's UUID int-array}. Player passengers never appear
	// in the vehicle's own Passengers list.
	if vid := sess.riding.Load(); vid != 0 && ents != nil {
		if ve, ok := ents.GetPtr(vid); ok {
			vm := entitySaveMap(ve, now, ents).m
			if typeName, ok := EntityTypeName(ve.Type); ok {
				vm["id"] = "minecraft:" + typeName
			}
			m["RootVehicle"] = map[string]any{
				"Entity": vm,
				"Attach": []int32{
					int32(ve.UUID[0])<<24 | int32(ve.UUID[1])<<16 | int32(ve.UUID[2])<<8 | int32(ve.UUID[3]),
					int32(ve.UUID[4])<<24 | int32(ve.UUID[5])<<16 | int32(ve.UUID[6])<<8 | int32(ve.UUID[7]),
					int32(ve.UUID[8])<<24 | int32(ve.UUID[9])<<16 | int32(ve.UUID[10])<<8 | int32(ve.UUID[11]),
					int32(ve.UUID[12])<<24 | int32(ve.UUID[13])<<16 | int32(ve.UUID[14])<<8 | int32(ve.UUID[15]),
				},
			}
		}
	}
	ender := nbt.List{Elem: nbt.TagCompound}
	for i, it := range sess.ender {
		if !it.Empty() {
			ender.Items = append(ender.Items, o.item(it, itemNBTSlotted(it, int8(i))))
		}
	}
	m["EnderItems"] = ender
	sess.invMu.Unlock()
	sess.effMu.Lock()
	if len(sess.effects) > 0 {
		m["active_effects"] = mobEffectsNBT(sess.effects, sess.effectNow())
	}
	sess.effMu.Unlock()
	return m
}

// resolveDataEntity parses the target token — @s/@p/@a/@r/@e
// selectors or a player name — into the single entity it names.
func (s *Server) resolveDataEntity(player, tok string, tokIdx int) (*dataEntity, *reply) {
	sender := s.findSessionByName(player)
	cands, rep := s.selectDataEntities(sender, tok, tokIdx, true, nil)
	if rep != nil {
		return nil, rep
	}
	if len(cands) == 0 {
		r := componentReply(commandError("argument.entity.notfound.entity"))
		return nil, &r
	}
	if len(cands) > 1 {
		r := errToken("argument.entity.toomany", 0)
		return nil, &r
	}
	return cands[0], nil
}

// selectorSpec is the parsed @x[...] argument list. Each option the
// vanilla parser accepts lands on a term list: repeatable options
// (gamemode, tag, nbt, predicate, scores, advancements) accumulate;
// single options (type, name, team, sort, limit, the position set)
// error `argument.entity.options.inapplicable` on a repeat.
type selectorSpec struct {
	variable   byte // 'e','a','p','r','s'
	types      []selTerm
	modes      []selTerm
	names      []selTerm
	tags       []selTerm
	team       *selTerm
	limit      int
	hasLimit   bool
	sortBy     string
	dist       *selRange
	level      *selRange
	xrot       *selRange
	yrot       *selRange
	scores     []selScore
	nbts       []selNBT
	preds      []string
	advs       []selAdv
	typePos    bool // a non-negated type= was used
	x, y, z    float64
	posSet     [3]bool // which of x/y/z were given
	hasPos     bool
	dx, dy, dz float64
	hasVol     bool
	// worldLimited mirrors EntitySelector.worldLimited: set once any
	// of x/y/z/dx/dy/dz/distance parse. A world-limited selector
	// searches only the source's level (the execute-fork `in`
	// dimension); a free selector searches every level on the
	// server — an `in <dim>` fork never narrows it.
	worldLimited bool
}

// selTerm is a value with a leading-! negation flag.
type selTerm struct {
	val string
	tag bool // type= only: the value started with #
	neg bool
}

// singleMaxRes is the static match cap the single-entity argument
// types check at parse: @e/@a and explicit limits above one reject
// with argument.entity.toomany before the selector ever runs.
func (spec selectorSpec) singleMaxRes() int {
	if spec.hasLimit {
		return spec.limit
	}
	switch spec.variable {
	case 'e', 'a':
		return 1 << 30
	}
	return 1
}

// selRange is `lo..hi` with either bound optional; lo/hi default to
// the double extremes.
type selRange struct {
	lo, hi float64
}

func (r selRange) test(v float64) bool { return v >= r.lo && v <= r.hi }

// selScore is one scores={objective=range} entry.
type selScore struct {
	obj string
	r   selRange
}

// selNBT is one nbt={...} term; the value is the parsed compound.
type selNBT struct {
	m   map[string]any
	neg bool
}

// selAdv is one advancements={id=...} entry: a bare id or =true asks
// the advancement done, =false asks it not done, and ={crit=bool,...}
// asks each criterion's progress.
type selAdv struct {
	id    string
	done  *bool
	crits []selTerm
}

// parseRangeF64 reads `a`, `a..`, `..b`, `a..b`.
func parseRangeF64(v string) (selRange, bool) {
	if i := strings.Index(v, ".."); i >= 0 {
		var r selRange
		r.lo, r.hi = math.Inf(-1), math.Inf(1)
		if i > 0 {
			f, err := strconv.ParseFloat(v[:i], 64)
			if err != nil {
				return selRange{}, false
			}
			r.lo = f
		}
		if i+2 < len(v) {
			f, err := strconv.ParseFloat(v[i+2:], 64)
			if err != nil {
				return selRange{}, false
			}
			r.hi = f
		}
		return r, true
	}
	f, err := strconv.ParseFloat(v, 64)
	if err != nil {
		return selRange{}, false
	}
	return selRange{f, f}, true
}

// splitSelectorArgs splits the bracket body on top-level commas,
// tracking {} nesting and " quotes; it returns each piece with its
// byte offset in the original body for error cursors.
func splitSelectorArgs(body string) ([]string, []int, bool) {
	var parts []string
	var offs []int
	depth := 0
	inQuote := false
	esc := false
	start := 0
	for i := 0; i < len(body); i++ {
		c := body[i]
		switch {
		case esc:
			esc = false
		case inQuote:
			switch c {
			case '\\':
				esc = true
			case '"':
				inQuote = false
			}
		case c == '"':
			inQuote = true
		case c == '{' || c == '[':
			depth++
		case c == '}' || c == ']':
			depth--
		case c == ',' && depth == 0:
			parts = append(parts, body[start:i])
			offs = append(offs, start)
			start = i + 1
		}
	}
	if inQuote {
		return nil, nil, false
	}
	// An unclosed { still splits fine — the option parser catches the
	// real error inside the value.
	if depth < 0 {
		return nil, nil, false
	}
	parts = append(parts, body[start:])
	offs = append(offs, start)
	return parts, offs, true
}

// parseSelector decodes `@e[type=pig,limit=1]` style arguments. It
// returns a spec plus nil, or a parse error reply on failure — keys
// and withs copied off the real server's messages.
func parseSelector(tok string, tokIdx int) (selectorSpec, *reply) {
	bad := func(key string, off int, with ...any) (selectorSpec, *reply) {
		r := errTokenOff(key, tokIdx, off, with...)
		return selectorSpec{}, &r
	}
	if len(tok) < 2 || tok[0] != '@' {
		return bad("command.unknown.argument", 0)
	}
	spec := selectorSpec{variable: tok[1], sortBy: ""}
	switch spec.variable {
	case 'e', 'a', 'p', 'r', 's', 'n':
	default:
		return bad("argument.entity.selector.unknown", 1, string([]rune(tok)[:2]))
	}
	rest := tok[2:]
	if rest == "" {
		return spec, nil
	}
	if rest[0] != '[' {
		return bad("command.unknown.argument", 0)
	}
	// The failMark offset is measured from the whole input; the
	// selector is one token, so the reported offset is the index of
	// the bad text inside it.
	// Report an invalid option before a missing closing bracket. Keep
	// byte offsets relative to the untrimmed selector for error contexts.
	inner, closed := strings.CutSuffix(rest[1:], "]")
	parts, offs, ok := splitSelectorArgs(inner)
	if !ok {
		return bad("command.unknown.argument", 2)
	}
	singleUsed := map[string]bool{}
	typeSeen := false
	for pi, part := range parts {
		skip := snbtSkipWhitespace(part, 0)
		part = strings.TrimSpace(part[skip:])
		if part == "" {
			continue
		}
		optOff := 3 + offs[pi] + skip
		eq := strings.Index(part, "=")
		key := part
		if eq >= 0 {
			key = strings.TrimSpace(part[:eq])
		}
		// Vanilla resolves the option name before it ever looks for
		// the `=`: an unknown name errors options.unknown, a known
		// name without a value errors options.valueless.
		if !selOptionNames[key] {
			return bad("argument.entity.options.unknown", optOff, key)
		}
		if eq < 0 {
			return bad("argument.entity.options.valueless", optOff, key)
		}
		start := snbtSkipWhitespace(part, eq+1)
		val := part[start:]
		voff := optOff + start
		neg := strings.HasPrefix(val, "!")
		negFree := val
		if neg {
			negFree = val[1:]
		}
		markSingle := func() *reply {
			if singleUsed[key] {
				r := errTokenOff("argument.entity.options.inapplicable", tokIdx, optOff, key)
				return &r
			}
			singleUsed[key] = true
			return nil
		}
		switch key {
		case "type":
			// type= may repeat only while every use is negated. The
			// error cursor differs by the history: once a positive
			// type was seen the next type= errors at its key, but a
			// positive arriving after only negatives lands the cursor
			// on the value — the handler reads it before complaining.
			if typeSeen {
				if spec.typePos {
					return bad("argument.entity.options.inapplicable", optOff, "type")
				}
				if !neg {
					return bad("argument.entity.options.inapplicable", voff, "type")
				}
			}
			typeSeen = true
			if !neg {
				spec.typePos = true
			}
			t := selTerm{neg: neg}
			if strings.HasPrefix(negFree, "#") {
				t.tag = true
				negFree = negFree[1:]
			}
			if t.tag {
				t.val = strings.TrimPrefix(negFree, "minecraft:")
				spec.types = append(spec.types, t)
				break
			}
			// A character that cannot be in an id ends the value:
			// junk after a valid prefix is "unterminated" at the
			// junk, a value that starts invalid - or is empty - is
			// type.invalid naming what the id parse produced.
			idEnd := 0
			for idEnd < len(negFree) && isSelIDChar(negFree[idEnd]) {
				idEnd++
			}
			if idEnd < len(negFree) && idEnd > 0 {
				return bad("argument.entity.options.unterminated", voff+idEnd)
			}
			norm := negFree[:idEnd]
			shown := "minecraft:"
			if norm != "" && idEnd == len(negFree) {
				shown = norm
				if !strings.Contains(norm, ":") {
					shown = "minecraft:" + norm
				}
			}
			lookup := strings.TrimPrefix(shown, "minecraft:")
			if _, ok := EntityTypeID(lookup); !ok && lookup != "player" {
				return bad("argument.entity.options.type.invalid", voff, shown)
			}
			t.val = lookup
			spec.types = append(spec.types, t)
		case "gamemode":
			if r := markSingle(); r != nil {
				return selectorSpec{}, r
			}
			switch negFree {
			case "survival", "creative", "adventure", "spectator":
			default:
				return bad("argument.entity.options.mode.invalid", voff, negFree)
			}
			spec.modes = append(spec.modes, selTerm{val: negFree, neg: neg})
		case "limit":
			// @s takes no shaping options.
			if spec.variable == 's' {
				return bad("argument.entity.options.inapplicable", optOff, "limit")
			}
			if r := markSingle(); r != nil {
				return selectorSpec{}, r
			}
			n, err := strconv.Atoi(val)
			if err != nil {
				return bad("parsing.int.expected", voff)
			}
			if n < 1 {
				return bad("argument.entity.options.limit.toosmall", voff)
			}
			spec.limit, spec.hasLimit = n, true
		case "sort":
			if spec.variable == 's' {
				return bad("argument.entity.options.inapplicable", optOff, "sort")
			}
			if r := markSingle(); r != nil {
				return selectorSpec{}, r
			}
			switch val {
			case "nearest", "furthest", "random", "arbitrary":
			default:
				return bad("argument.entity.options.sort.irreversible", voff, val)
			}
			spec.sortBy = val
		case "distance":
			if r := markSingle(); r != nil {
				return selectorSpec{}, r
			}
			r, loSet, hiSet, rerr := parseRangeStrict(val)
			if rerr != "" {
				return bad("argument.range."+rerr, voff)
			}
			if (loSet && r.lo < 0) || (hiSet && r.hi < 0) {
				return bad("argument.entity.options.distance.negative", voff)
			}
			spec.dist = &r
			spec.worldLimited = true
		case "level":
			if r := markSingle(); r != nil {
				return selectorSpec{}, r
			}
			r, _, _, rerr := parseRangeStrict(val)
			if rerr != "" {
				return bad("argument.range."+rerr, voff)
			}
			spec.level = &r
		case "x_rotation", "y_rotation":
			if r := markSingle(); r != nil {
				return selectorSpec{}, r
			}
			// Rotations wrap degrees, so a lo>hi pair is legal — the
			// range parses again without the swap check.
			r, _, _, rerr := parseRangeStrict(val)
			if rerr == "swapped" {
				r, _ = parseRangeF64(val)
			} else if rerr != "" {
				return bad("argument.range."+rerr, voff)
			}
			if key == "x_rotation" {
				spec.xrot = &r
			} else {
				spec.yrot = &r
			}
		case "x", "y", "z", "dx", "dy", "dz":
			if r := markSingle(); r != nil {
				return selectorSpec{}, r
			}
			f, err := strconv.ParseFloat(val, 64)
			if err != nil {
				return bad("parsing.double.expected", voff)
			}
			switch key {
			case "x":
				spec.x, spec.posSet[0] = f, true
			case "y":
				spec.y, spec.posSet[1] = f, true
			case "z":
				spec.z, spec.posSet[2] = f, true
			case "dx":
				spec.dx = f
			case "dy":
				spec.dy = f
			case "dz":
				spec.dz = f
			}
			if key[0] == 'd' {
				spec.hasVol = true
			} else {
				spec.hasPos = true
			}
			spec.worldLimited = true
		case "name":
			if r := markSingle(); r != nil {
				return selectorSpec{}, r
			}
			spec.names = append(spec.names, selTerm{val: unquote(negFree), neg: neg})
		case "tag":
			spec.tags = append(spec.tags, selTerm{val: negFree, neg: neg})
		case "team":
			if r := markSingle(); r != nil {
				return selectorSpec{}, r
			}
			spec.team = &selTerm{val: negFree, neg: neg}
		case "scores":
			if r := markSingle(); r != nil {
				return selectorSpec{}, r
			}
			if len(val) < 2 || val[0] != '{' || val[len(val)-1] != '}' {
				return bad("parsing.expected", voff, "{")
			}
			for _, e := range strings.Split(val[1:len(val)-1], ",") {
				if e == "" {
					continue
				}
				eo := voff + strings.Index(val, e)
				kv := strings.SplitN(e, "=", 2)
				if len(kv) != 2 {
					return bad("parsing.expected", eo+len(kv[0]), "=")
				}
				r, _, _, rerr := parseRangeStrict(kv[1])
				if rerr != "" {
					return bad("argument.range."+rerr, eo+len(kv[0])+1)
				}
				spec.scores = append(spec.scores, selScore{obj: kv[0], r: r})
			}
		case "nbt":
			tg, _, serr := parseSNBTTag(negFree, 0)
			if serr != nil {
				// The snbt failure reports its own cursor past the
				// value start; expected.compound lands at value end.
				return bad(serr.key, voff+boolOff(neg)+serr.pos, serr.with...)
			}
			if tg == nil || tg.kind != snbtCompound {
				return bad("argument.nbt.expected.compound", voff+len(val))
			}
			m, _ := snbtToValue(tg).(map[string]any)
			spec.nbts = append(spec.nbts, selNBT{m: m, neg: neg})
		case "advancements":
			if r := markSingle(); r != nil {
				return selectorSpec{}, r
			}
			if len(val) < 2 || val[0] != '{' || val[len(val)-1] != '}' {
				return bad("parsing.expected", voff, "{")
			}
			entries, _, ok := splitSelectorArgs(val[1 : len(val)-1])
			if !ok {
				return bad("command.unknown.argument", voff)
			}
			for _, e := range entries {
				if e == "" {
					continue
				}
				ad := selAdv{}
				if eq2 := strings.Index(e, "="); eq2 >= 0 {
					ad.id = e[:eq2]
					v := e[eq2+1:]
					if strings.HasPrefix(v, "{") {
						for _, c := range splitKV(v[1 : len(v)-1]) {
							ck, cv, cok := strings.Cut(c, "=")
							_ = ck
							want := true
							if cok {
								want = cv != "false"
							}
							ad.crits = append(ad.crits, selTerm{val: ck, neg: !want})
						}
					} else if v == "true" || v == "false" {
						b := v == "true"
						ad.done = &b
					} else {
						return bad("parsing.bool.invalid", voff+strings.Index(val, e)+eq2+1, v)
					}
				} else {
					ad.id = e
					b := true
					ad.done = &b
				}
				if id, err := advancementReferenceID(ad.id); err == nil {
					ad.id = id
				}
				spec.advs = append(spec.advs, ad)
			}
		case "predicate":
			if strings.HasPrefix(negFree, "#") {
				return bad("argument.entity.options.unterminated", voff+boolOff(neg))
			}
			spec.preds = append(spec.preds, val)
		}
	}
	if !closed {
		return bad("argument.entity.options.unterminated", len(tok))
	}
	return spec, nil
}

// selOptionNames is the vanilla selector-option registry; the lookup
// runs before the value so `foo` and `foo=bar` both report it unknown.
var selOptionNames = map[string]bool{
	"x": true, "y": true, "z": true, "dx": true, "dy": true, "dz": true,
	"distance": true, "limit": true, "sort": true, "gamemode": true,
	"level": true, "name": true, "type": true, "team": true, "tag": true,
	"nbt": true, "scores": true, "predicate": true, "advancements": true,
	"x_rotation": true, "y_rotation": true,
}

// isSelIDChar covers the characters a namespaced id may contain.
func isSelIDChar(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= '0' && c <= '9' ||
		c == '_' || c == '.' || c == '/' || c == '-' || c == ':'
}

func boolOff(neg bool) int {
	if neg {
		return 1
	}
	return 0
}

// parseRangeStrict parses `a`, `a..`, `..b`, `a..b` like vanilla's
// MinMaxBounds: no digits at all or a bad numeral is "empty", a lo>hi
// pair is "swapped". It reports which ends were present so callers can
// check signedness only on given bounds (`..-1` and bare `..` differ).
func parseRangeStrict(v string) (selRange, bool, bool, string) {
	r := selRange{math.Inf(-1), math.Inf(1)}
	var loSet, hiSet bool
	if i := strings.Index(v, ".."); i >= 0 {
		if len(v) == 2 {
			return selRange{}, false, false, "empty"
		}
		if i > 0 {
			f, err := strconv.ParseFloat(v[:i], 64)
			if err != nil {
				return selRange{}, false, false, "empty"
			}
			r.lo, loSet = f, true
		}
		if i+2 < len(v) {
			f, err := strconv.ParseFloat(v[i+2:], 64)
			if err != nil {
				return selRange{}, false, false, "empty"
			}
			r.hi, hiSet = f, true
		}
		if loSet && hiSet && r.lo > r.hi {
			return selRange{}, false, false, "swapped"
		}
		return r, loSet, hiSet, ""
	}
	f, err := strconv.ParseFloat(v, 64)
	if err != nil {
		return selRange{}, false, false, "empty"
	}
	return selRange{f, f}, true, true, ""
}

// splitKV splits an SNBT-ish entry list on commas — criteria maps are
// shallow, no nested braces expected.
func splitKV(body string) []string {
	var out []string
	for _, e := range strings.Split(body, ",") {
		if e != "" {
			out = append(out, e)
		}
	}
	return out
}

// selectDataEntities gathers the entities a selector names: sessions
// plus dimension entities filtered by the spec. Players carry type
// minecraft:player for @e. srcDim is the command source's level — the
// level a world-limited selector scopes to — and defaults to the
// sender's current dimension when nil.
func (s *Server) selectDataEntities(sender *Session, tok string, tokIdx int, single bool, srcDim *dimension) ([]*dataEntity, *reply) {
	if len(tok) == 0 || tok[0] != '@' {
		if sess := s.findSessionByName(tok); sess != nil {
			return []*dataEntity{{sess: sess}}, nil
		}
		if uuid, ok := commandEntityUUID(tok); ok {
			if target := s.commandEntityByUUID(sender, srcDim, uuid); target != nil {
				return []*dataEntity{target}, nil
			}
			r := componentReply(commandError("argument.entity.notfound.entity"))
			return nil, &r
		}
		r := componentReply(commandError("argument.entity.notfound.player"))
		return nil, &r
	}
	spec, serr := parseSelector(tok, tokIdx)
	if serr != nil {
		return nil, serr
	}
	return s.matchDataEntities(sender, spec, single, srcDim, false)
}

func commandEntityUUID(token string) ([16]byte, bool) {
	if len(token) != 36 || token[8] != '-' || token[13] != '-' || token[18] != '-' || token[23] != '-' {
		return [16]byte{}, false
	}
	uuid, err := parseProfileUUID(strings.ReplaceAll(token, "-", ""))
	return uuid, err == nil
}

func (s *Server) commandEntityByUUID(sender *Session, srcDim *dimension, uuid [16]byte) *dataEntity {
	if sess := s.sessionByUUID(uuid); sess != nil && sess.commandTargetable() {
		return &dataEntity{sess: sess}
	}
	if srcDim == nil {
		if sender != nil {
			srcDim = s.dimOf(sender.getName())
		} else if s.activeCommandSource != nil {
			srcDim = s.activeCommandSource.dim
		} else {
			srcDim = s.dims[dimOverworld]
		}
	}
	playerType := mustEntityType("player")
	var first, local *Entity
	for _, entity := range s.entities.Live() {
		if entity.UUID != uuid || entity.Type == playerType || entity.Dormant || !s.nativeBoatCommandVisible(entity) {
			continue
		}
		if first == nil || entity.ID < first.ID {
			first = entity
		}
		if srcDim != nil && entity.Dim == srcDim.name && (local == nil || entity.ID < local.ID) {
			local = entity
		}
	}
	if local != nil {
		return &dataEntity{mob: local}
	}
	if first != nil {
		return &dataEntity{mob: first}
	}
	return nil
}

func (s *Server) matchDataEntities(sender *Session, spec selectorSpec, single bool, srcDim *dimension, admittedJava bool) ([]*dataEntity, *reply) {
	var source *commandSourceFrame
	if sender == nil {
		// Dispatch for a different actor clears the scoped frame first.
		source = s.activeCommandSource
	} else {
		source = s.commandFrame(sender.getName())
	}
	// A single-entity argument (/data) rejects a multi-target selector
	// upfront unless it caps at limit=1; multi-target commands like
	// /kill resolve whatever matches.
	if single {
		maxRes := 1
		if spec.variable == 'e' || spec.variable == 'a' {
			maxRes = 1 << 30
		}
		if spec.hasLimit {
			maxRes = spec.limit
		}
		if maxRes > 1 {
			r := errToken("argument.entity.toomany", 0)
			return nil, &r
		}
	}
	if spec.variable == 's' {
		if source != nil {
			if source.executor == nil {
				return []*dataEntity{}, nil
			}
			anchor := source.pos
			for axis := range anchor {
				if spec.posSet[axis] {
					anchor[axis] = []float64{spec.x, spec.y, spec.z}[axis]
				}
			}
			if !s.selMatch(&spec, source.executor, anchor[0], anchor[1], anchor[2]) {
				return []*dataEntity{}, nil
			}
			return []*dataEntity{source.executor}, nil
		}
		if sender == nil {
			r := componentReply(commandError("argument.entity.notfound.entity"))
			return nil, &r
		}
		// Inside an execute fork the sender's @s is the bound executor.
		// The executor is still filtered by the options — @s[type=pig]
		// on a player fails rather than matching the player.
		var self *dataEntity
		if sender.execEnt != nil {
			self = sender.execEnt
		} else {
			self = &dataEntity{sess: sender}
		}
		sx, sy, sz, _, _ := self.posRot()
		if !s.selMatch(&spec, self, sx, sy, sz) {
			return []*dataEntity{}, nil
		}
		return []*dataEntity{self}, nil
	}
	ax, ay, az := float64(0), float64(0), float64(0)
	if source != nil {
		ax, ay, az = source.pos[0], source.pos[1], source.pos[2]
	} else if sender != nil && sender.execPos != nil {
		ax, ay, az = sender.execPos[0], sender.execPos[1], sender.execPos[2]
	} else if sender != nil && sender.execEnt != nil && sender.execEnt.mob != nil {
		ax, ay, az = sender.execEnt.mob.X, sender.execEnt.mob.Y, sender.execEnt.mob.Z
	} else if sender != nil {
		ax, ay, az, _, _, _ = sender.Pos()
	}
	// x/y/z override their own axis of the anchor only.
	if spec.posSet[0] {
		ax = spec.x
	}
	if spec.posSet[1] {
		ay = spec.y
	}
	if spec.posSet[2] {
		az = spec.z
	}
	dim := ""
	if srcDim != nil {
		dim = srcDim.name
	} else if source != nil && source.dim != nil {
		dim = source.dim.name
	} else if sender != nil {
		dim = sender.dimName()
	}
	var cands []*dataEntity
	addSess := func(sess *Session) {
		if sess.state.Load() != StatePlay {
			return
		}
		// A world-limited selector searches only the source's level.
		if spec.worldLimited && sess.dimName() != dim {
			return
		}
		// @e/@n run the entity list, which drops dead players;
		// @a/@p/@r walk the player list that still holds them.
		if (spec.variable == 'e' || spec.variable == 'n') && sess.dead {
			return
		}
		if !s.selMatch(&spec, &dataEntity{sess: sess}, ax, ay, az) {
			return
		}
		cands = append(cands, &dataEntity{sess: sess})
	}
	switch spec.variable {
	case 'a', 'p', 'r', 'e', 'n':
		if admittedJava {
			for _, sess := range s.statusPlayers {
				addSess(sess)
			}
		} else {
			s.sessions.Range(func(_, v any) bool {
				addSess(v.(*Session))
				return true
			})
		}
	}
	if spec.variable == 'e' || spec.variable == 'n' {
		var mobs []*dataEntity
		for _, e := range s.entities.All() {
			// Vanilla's selector never returns a dying-but-unremoved
			// corpse: measured on 26.2 — a dead pig's @e pick went
			// empty while the corpse still ticked its 20-tick window.
			// A dormant entity — teleported or summoned into a
			// dimension holding no players — is parked with its chunk
			// and invisible to every selector until it wakes.
			if e.Dying || e.Dormant || (e.Living && e.Health <= 0) || !s.nativeBoatCommandVisible(&e) {
				continue
			}
			if spec.worldLimited && e.Dim != dim {
				continue
			}
			if n, _ := EntityTypeName(e.Type); n == "player" {
				// Player entity records double their session — the
				// session candidates already cover them.
				continue
			}
			if ptr, ok := s.entities.GetPtr(e.ID); ok {
				mobs = append(mobs, &dataEntity{mob: ptr})
			}
		}
		sort.Slice(mobs, func(i, j int) bool { return mobs[i].mob.ID < mobs[j].mob.ID })
		for _, de := range mobs {
			if s.selMatch(&spec, de, ax, ay, az) {
				cands = append(cands, de)
			}
		}
	}
	distOf := func(d *dataEntity) float64 {
		var x, y, z float64
		if d.sess != nil {
			x, y, z, _, _, _ = d.sess.Pos()
		} else {
			x, y, z = d.mob.X, d.mob.Y, d.mob.Z
		}
		dx, dy, dz := x-ax, y-ay, z-az
		return float64(dx*dx) + float64(dy*dy) + float64(dz*dz)
	}
	sortBy := spec.sortBy
	if sortBy == "" {
		// @p/@n default to nearest, @r to random, @e/@a to gather order.
		switch spec.variable {
		case 'p', 'n':
			sortBy = "nearest"
		case 'r':
			sortBy = "random"
		}
	}
	switch sortBy {
	case "furthest":
		sort.SliceStable(cands, func(i, j int) bool { return distOf(cands[i]) > distOf(cands[j]) })
	case "nearest":
		sort.SliceStable(cands, func(i, j int) bool { return distOf(cands[i]) < distOf(cands[j]) })
	case "random":
		rand.Shuffle(len(cands), func(i, j int) { cands[i], cands[j] = cands[j], cands[i] })
	}
	if !spec.hasLimit && (spec.variable == 'p' || spec.variable == 'r' || spec.variable == 'n') {
		spec.limit, spec.hasLimit = 1, true
	}
	if spec.hasLimit && spec.limit >= 0 && len(cands) > spec.limit {
		cands = cands[:spec.limit]
	}
	return cands, nil
}

// selMatch applies every parsed option to one candidate: sessions and
// dimension mobs share the checks, with non-players failing the
// player-bound options (gamemode, level, advancements) the way the
// real server's instanceof tests exclude them.
func (s *Server) selMatch(spec *selectorSpec, d *dataEntity, ax, ay, az float64) bool {
	px, py, pz, pitch, yaw := d.posRot()
	name := d.selName()
	holder := d.selHolder()

	for _, t := range spec.types {
		matched := false
		if t.tag {
			matched = d.entityInTag(t.val)
		} else {
			matched = d.typeName() == t.val
		}
		if matched == t.neg {
			return false
		}
	}
	// gamemode/level bind to players only — non-players fail even the
	// negated forms.
	if len(spec.modes) > 0 || spec.level != nil {
		if d.sess == nil {
			return false
		}
		for _, m := range spec.modes {
			if (gamemodeNameOf(d.sess) == m.val) == m.neg {
				return false
			}
		}
		if spec.level != nil && !spec.level.test(float64(d.sess.xpLevel)) {
			return false
		}
	}
	for _, n := range spec.names {
		if (name == n.val) == n.neg {
			return false
		}
	}
	for _, t := range spec.tags {
		// An empty value tests tag-lessness itself: tag= wants no
		// tags at all, tag=! wants at least one.
		if t.val == "" {
			if (d.tagCount() == 0) == t.neg {
				return false
			}
			continue
		}
		if d.hasTag(t.val) == t.neg {
			return false
		}
	}
	if spec.team != nil {
		tm := s.teamOf(holder)
		tn := ""
		if tm != nil {
			tn = tm.name
		}
		switch {
		case spec.team.val == "" && spec.team.neg:
			if tn == "" {
				return false
			}
		case spec.team.val == "":
			if tn != "" {
				return false
			}
		case spec.team.neg:
			if tn == spec.team.val {
				return false
			}
		default:
			if tn != spec.team.val {
				return false
			}
		}
	}
	for _, sc := range spec.scores {
		scv, ok := s.board.scores[holder][sc.obj]
		if !ok || !sc.r.test(float64(scv.value)) {
			return false
		}
	}
	for _, nb := range spec.nbts {
		if d.nbtMatches(nb.m, s.clock.count, s.entities) == nb.neg {
			return false
		}
	}
	// No predicate table exists — a predicate term fails everything.
	if len(spec.preds) > 0 {
		return false
	}
	for _, ad := range spec.advs {
		if d.sess == nil || !d.sess.advMatch(ad) {
			return false
		}
	}
	if spec.dist != nil {
		dx, dy, dz := px-ax, py-ay, pz-az
		if d := math.Sqrt(float64(dx*dx) + float64(dy*dy) + float64(dz*dz)); d < spec.dist.lo || d > spec.dist.hi {
			return false
		}
	}
	if spec.hasVol {
		// Vanilla's box per axis is [a+d, a] when d<0 else
		// [a, a+d+1], moved to the anchor; an entity matches when
		// its bounding box intersects, not when its position is in.
		lo := func(a, dv float64) float64 {
			if dv < 0 {
				return a + dv
			}
			return a
		}
		hi := func(a, dv float64) float64 {
			if dv < 0 {
				return a
			}
			return a + dv + 1
		}
		w, h := d.aabbDims()
		ex0, ey0, ez0 := px-w/2, py, pz-w/2
		ex1, ey1, ez1 := px+w/2, py+h, pz+w/2
		if d.mob != nil && d.mob.WeldedPos != nil {
			wp := *d.mob.WeldedPos
			if wp == [3]float64{px, py, pz} {
				// A passenger welded to a seat keeps the
				// riding box: the type's box centered on the
				// seat point, not feet-anchored — it reaches
				// half a bb below pos and persists after
				// dismount until the entity moves again.
				ab := mobBounds(d.mob.Type)
				aw, ah := ab[0], ab[1]
				ex0, ey0, ez0 = px-aw/2, py-ah/2, pz-aw/2
				ex1, ey1, ez1 = px+aw/2, py+ah/2, pz+aw/2
			} else {
				// The entity moved off the seat — the welded
				// box reverts to feet-anchored like vanilla's
				// next setPos rebuild.
				d.mob.WeldedPos = nil
			}
		}
		vx0, vy0, vz0 := lo(ax, spec.dx), lo(ay, spec.dy), lo(az, spec.dz)
		vx1, vy1, vz1 := hi(ax, spec.dx), hi(ay, spec.dy), hi(az, spec.dz)
		if vx0 >= ex1 || vx1 <= ex0 || vy0 >= ey1 || vy1 <= ey0 || vz0 >= ez1 || vz1 <= ez0 {
			return false
		}
	}
	if spec.xrot != nil && !selRotMatch(spec.xrot, pitch) {
		return false
	}
	if spec.yrot != nil && !selRotMatch(spec.yrot, yaw) {
		return false
	}
	return true
}

// selRotMatch is vanilla's rotation predicate: the range bounds are
// themselves wrapped into (-180,180] — missing ends default to 0 and
// 359 — and a wrapped lo>hi tests the wrap-around union.
func selRotMatch(r *selRange, v float64) bool {
	wrap := func(f float64) float64 {
		f = math.Mod(f, 360)
		if f >= 180 {
			f -= 360
		}
		if f < -180 {
			f += 360
		}
		return f
	}
	lo, hi := 0.0, wrap(359)
	if r.lo != math.Inf(-1) {
		lo = wrap(r.lo)
	}
	if r.hi != math.Inf(1) {
		hi = wrap(r.hi)
	}
	wv := wrap(v)
	if lo <= hi {
		return wv >= lo && wv <= hi
	}
	return wv >= lo || wv <= hi
}

// posRot reads the candidate's position and rotation.
func (d *dataEntity) posRot() (x, y, z, pitch, yaw float64) {
	if d.sess != nil {
		x, y, z, yw, pt, _ := d.sess.Pos()
		return x, y, z, float64(pt), float64(yw)
	}
	return d.mob.X, d.mob.Y, d.mob.Z, float64(d.mob.Pitch), float64(d.mob.Yaw)
}

// selName is the name name= matches: a player's name, a mob's custom
// name, else the mob's type display.
func (d *dataEntity) selName() string {
	if d.sess != nil {
		return d.sess.getName()
	}
	if d.mob.CustomName != "" {
		return d.mob.CustomName
	}
	n, _ := EntityTypeName(d.mob.Type)
	return n
}

// aabbDims is the entity's bounding-box size — vanilla anchors the
// box at the feet, centered on x/z.
func (d *dataEntity) aabbDims() (w, h float64) {
	if d.sess != nil {
		return 0.6, 1.8
	}
	b := entityBBDims(d.mob)
	return b[0], b[1]
}

// selHolder is the scoreboard/team lookup key — the player name, or
// the mob's UUID string like vanilla's getScoreboardName.
func (d *dataEntity) selHolder() string {
	if d.sess != nil {
		return d.sess.getName()
	}
	u := d.mob.UUID
	return fmt.Sprintf("%x-%x-%x-%x-%x", u[0:4], u[4:6], u[6:8], u[8:10], u[10:16])
}

// typeName is the entity's namespaced type (player included).
func (d *dataEntity) typeName() string {
	if d.sess != nil {
		return "player"
	}
	n, _ := EntityTypeName(d.mob.Type)
	return n
}

// entityInTag reports whether the entity's type belongs to a named
// entity-type tag — the subset the suite exercises is a literal table.
var entityTags = map[string][]string{
	"accepts_iron_golem_gift":         {"copper_golem"},
	"aquatic":                         {"axolotl", "cod", "dolphin", "elder_guardian", "glow_squid", "guardian", "nautilus", "pufferfish", "salmon", "squid", "tadpole", "tropical_fish", "turtle", "zombie_nautilus"},
	"arrows":                          {"arrow", "spectral_arrow"},
	"arthropod":                       {"bee", "cave_spider", "endermite", "silverfish", "spider"},
	"axolotl_always_hostiles":         {"drowned", "elder_guardian", "guardian"},
	"axolotl_hunt_targets":            {"cod", "glow_squid", "pufferfish", "salmon", "squid", "tadpole", "tropical_fish"},
	"beehive_inhabitors":              {"bee"},
	"boat":                            {"acacia_boat", "bamboo_raft", "birch_boat", "cherry_boat", "dark_oak_boat", "jungle_boat", "mangrove_boat", "oak_boat", "pale_oak_boat", "spruce_boat"},
	"burn_in_daylight":                {"bogged", "drowned", "phantom", "skeleton", "stray", "wither_skeleton", "zombie", "zombie_horse", "zombie_nautilus", "zombie_villager"},
	"can_breathe_under_water":         {"armor_stand", "axolotl", "bogged", "camel_husk", "cod", "copper_golem", "drowned", "elder_guardian", "frog", "glow_squid", "guardian", "husk", "nautilus", "parched", "phantom", "pufferfish", "salmon", "skeleton", "skeleton_horse", "squid", "stray", "tadpole", "tropical_fish", "turtle", "wither", "wither_skeleton", "zoglin", "zombie", "zombie_horse", "zombie_nautilus", "zombie_villager", "zombified_piglin"},
	"can_equip_harness":               {"happy_ghast"},
	"can_equip_saddle":                {"camel", "camel_husk", "donkey", "horse", "mule", "nautilus", "pig", "skeleton_horse", "strider", "zombie_horse", "zombie_nautilus"},
	"can_float_while_ridden":          {"camel", "camel_husk", "donkey", "horse", "mule", "zombie_horse"},
	"can_turn_in_boats":               {"breeze"},
	"can_wear_horse_armor":            {"horse", "zombie_horse"},
	"can_wear_nautilus_armor":         {"nautilus", "zombie_nautilus"},
	"candidate_for_iron_golem_gift":   {"copper_golem", "villager"},
	"cannot_be_age_locked":            {"skeleton_horse", "villager", "zombie_horse"},
	"cannot_be_pushed_onto_boats":     {"cod", "creaking", "dolphin", "elder_guardian", "glow_squid", "nautilus", "player", "pufferfish", "salmon", "squid", "sulfur_cube", "tadpole", "tropical_fish", "zombie_nautilus"},
	"deflects_projectiles":            {"breeze"},
	"dismounts_underwater":            {"camel", "chicken", "donkey", "happy_ghast", "horse", "llama", "mule", "pig", "ravager", "spider", "strider", "trader_llama", "zombie_horse"},
	"fall_damage_immune":              {"allay", "bat", "bee", "blaze", "breeze", "cat", "chicken", "copper_golem", "ghast", "happy_ghast", "iron_golem", "magma_cube", "ocelot", "parrot", "phantom", "shulker", "snow_golem", "wither"},
	"followable_friendly_mobs":        {"armadillo", "bee", "camel", "cat", "chicken", "cow", "donkey", "fox", "goat", "happy_ghast", "horse", "llama", "mule", "ocelot", "panda", "parrot", "pig", "polar_bear", "rabbit", "sheep", "skeleton_horse", "sniffer", "strider", "villager", "wolf"},
	"freeze_hurts_extra_types":        {"blaze", "magma_cube", "strider"},
	"freeze_immune_entity_types":      {"polar_bear", "snow_golem", "stray", "wither"},
	"frog_food":                       {"magma_cube", "slime"},
	"ignores_poison_and_regen":        {"bogged", "camel_husk", "drowned", "husk", "parched", "phantom", "skeleton", "skeleton_horse", "stray", "wither", "wither_skeleton", "zoglin", "zombie", "zombie_horse", "zombie_nautilus", "zombie_villager", "zombified_piglin"},
	"illager":                         {"evoker", "illusioner", "pillager", "vindicator"},
	"illager_friends":                 {"evoker", "illusioner", "pillager", "vindicator"},
	"immune_to_infested":              {"silverfish"},
	"immune_to_oozing":                {"slime"},
	"impact_projectiles":              {"arrow", "breeze_wind_charge", "dragon_fireball", "egg", "fireball", "firework_rocket", "small_fireball", "snowball", "spectral_arrow", "trident", "wind_charge", "wither_skull"},
	"inverted_healing_and_harm":       {"bogged", "camel_husk", "drowned", "husk", "parched", "phantom", "skeleton", "skeleton_horse", "stray", "wither", "wither_skeleton", "zoglin", "zombie", "zombie_horse", "zombie_nautilus", "zombie_villager", "zombified_piglin"},
	"nautilus_hostiles":               {"pufferfish"},
	"no_anger_from_wind_charge":       {"bogged", "breeze", "cave_spider", "husk", "skeleton", "slime", "spider", "stray", "zombie"},
	"non_controlling_rider":           {"magma_cube", "slime", "sulfur_cube"},
	"not_affected_by_geysers":         {"ender_dragon"},
	"not_scary_for_pufferfish":        {"cod", "dolphin", "elder_guardian", "glow_squid", "guardian", "nautilus", "pufferfish", "salmon", "squid", "sulfur_cube", "tadpole", "tropical_fish", "turtle", "zombie_nautilus"},
	"powder_snow_walkable_mobs":       {"endermite", "fox", "rabbit", "silverfish"},
	"raiders":                         {"evoker", "illusioner", "pillager", "ravager", "vindicator", "witch"},
	"redirectable_projectile":         {"breeze_wind_charge", "fireball", "wind_charge"},
	"sensitive_to_bane_of_arthropods": {"bee", "cave_spider", "endermite", "silverfish", "spider"},
	"sensitive_to_impaling":           {"axolotl", "cod", "dolphin", "elder_guardian", "glow_squid", "guardian", "nautilus", "pufferfish", "salmon", "squid", "tadpole", "tropical_fish", "turtle", "zombie_nautilus"},
	"sensitive_to_smite":              {"bogged", "camel_husk", "drowned", "husk", "parched", "phantom", "skeleton", "skeleton_horse", "stray", "wither", "wither_skeleton", "zoglin", "zombie", "zombie_horse", "zombie_nautilus", "zombie_villager", "zombified_piglin"},
	"skeletons":                       {"bogged", "parched", "skeleton", "skeleton_horse", "stray", "wither_skeleton"},
	"undead":                          {"bogged", "camel_husk", "drowned", "husk", "parched", "phantom", "skeleton", "skeleton_horse", "stray", "wither", "wither_skeleton", "zoglin", "zombie", "zombie_horse", "zombie_nautilus", "zombie_villager", "zombified_piglin"},
	"wither_friends":                  {"bogged", "camel_husk", "drowned", "husk", "parched", "phantom", "skeleton", "skeleton_horse", "stray", "wither", "wither_skeleton", "zoglin", "zombie", "zombie_horse", "zombie_nautilus", "zombie_villager", "zombified_piglin"},
	"zombies":                         {"camel_husk", "drowned", "husk", "zoglin", "zombie", "zombie_horse", "zombie_nautilus", "zombie_villager", "zombified_piglin"},
}

func (d *dataEntity) entityInTag(tag string) bool {
	return entityTypeInTag(d.typeName(), tag)
}

// entityTypeInTag is the entity-type-name form of entityInTag: the
// tag lookup code that has no dataEntity at hand (projectile tick,
// attack dispatch) shares the same table.
func entityTypeInTag(typeName, tag string) bool {
	for _, t := range entityTags[strings.TrimPrefix(tag, "minecraft:")] {
		if t == typeName {
			return true
		}
	}
	return false
}

// hasTag reports scoreboard-tag membership: mobs carry it in Tags;
// players carry the tags /tag gave the session.
func (d *dataEntity) hasTag(tag string) bool {
	if d.sess != nil {
		d.sess.tagMu.Lock()
		defer d.sess.tagMu.Unlock()
		for _, t := range d.sess.tags {
			if t == tag {
				return true
			}
		}
		return false
	}
	for _, t := range mobTagList(d.mob) {
		if t == tag {
			return true
		}
	}
	return false
}

// tagCount is the size of the entity's tag set — an empty tag=
// selector tests against it rather than against a tag named "".
func (d *dataEntity) tagCount() int {
	if d.sess != nil {
		d.sess.tagMu.Lock()
		defer d.sess.tagMu.Unlock()
		return len(d.sess.tags)
	}
	return len(mobTagList(d.mob))
}

// nbtMatches is vanilla's compareNbt partial match: every pattern key
// must be present with an equal tag type and value; compounds and
// lists recurse, lists comparing elementwise.
func (d *dataEntity) nbtMatches(pattern map[string]any, now int64, ents *Manager) bool {
	var target map[string]any
	if d.sess != nil {
		target = playerSaveMap(d.sess, now, ents)
	} else {
		target = entitySaveMap(d.mob, now, ents).m
	}
	return nbtSubset(target, pattern)
}

func nbtSubset(target, pattern map[string]any) bool {
	for k, pv := range pattern {
		tv, ok := target[k]
		if !ok || !nbtPartialEqual(tv, pv) {
			return false
		}
	}
	return true
}

func nbtPartialEqual(tv, pv any) bool {
	tm, tok := tv.(map[string]any)
	pm, pok := pv.(map[string]any)
	if tok && pok {
		return nbtSubset(tm, pm)
	}
	tl, tok := tv.(nbt.List)
	pl, pok := pv.(nbt.List)
	if tok && pok {
		if len(pl.Items) == 0 {
			return len(tl.Items) == 0
		}
		// Vanilla's compareNbt list rule is existential, not
		// positional: every pattern element must match SOME target
		// element (inner compares stay partial-recursive).
		if len(pl.Items) > len(tl.Items) {
			return false
		}
		for _, pe := range pl.Items {
			found := false
			for _, te := range tl.Items {
				if nbtPartialEqual(te, pe) {
					found = true
					break
				}
			}
			if !found {
				return false
			}
		}
		return true
	}
	// Typed arrays are slices — == would panic; vanilla compares
	// element-wise and requires the same tag type.
	switch t := tv.(type) {
	case []byte:
		p, ok := pv.([]byte)
		return ok && bytes.Equal(t, p)
	case []int32:
		p, ok := pv.([]int32)
		return ok && slices.Equal(t, p)
	case []int64:
		p, ok := pv.([]int64)
		return ok && slices.Equal(t, p)
	}
	return tv == pv
}

// advMatch evaluates an advancements={...} selector term against the
// session's advancement progress; an id the registry lacks fails
// regardless of the requested state.
func (sess *Session) advMatch(ad selAdv) bool {
	meta := sess.server.gameAdvTable()[ad.id]
	if meta == nil {
		return false
	}
	sess.advMu.Lock()
	defer sess.advMu.Unlock()
	if ad.done != nil {
		return sess.advDone[ad.id] == *ad.done
	}
	for _, criterion := range ad.crits {
		// A missing criterion never satisfies a requested false state. An empty
		// criterion map, however, imposes no constraint on a known advancement.
		if !slices.Contains(meta.criteria, criterion.val) {
			return false
		}
		_, obtained := sess.advCrits[ad.id][criterion.val]
		if obtained == criterion.neg {
			return false
		}
	}
	return true
}

// gamemodeNameOf is the selector-visible mode name.
func gamemodeNameOf(sess *Session) string {
	return gameModeNames[sess.mode()]
}

// componentNBTValue reserializes a stored component for entity NBT.
// Literal names remain exact strings, including whitespace and text
// resembling component JSON. Structured components retain their NBT
// shape, except pure-text components collapse to a string.
func componentNBTValue(raw string, comp bool) any {
	if !comp {
		return raw
	}
	raw = strings.TrimSpace(raw)
	if text := componentLiteralText(raw); text != "" {
		return text
	}
	if tag, _, err := parseSNBTTag(raw, 0); err == nil && tag != nil {
		return normalizedComponentNBT(snbtToValue(tag))
	}
	return raw
}

// componentLiteralText extracts the text of a pure-literal component
// serialization — a {text:...} map with no siblings or style
// (tryCollapseToString's shape) — so the codec can emit the collapsed
// STRING form. Returns "" for structured contents.
func componentLiteralText(raw string) string {
	tag, _, err := parseSNBTTag(strings.TrimSpace(raw), 0)
	if err != nil || tag == nil || tag.vals == nil || len(tag.vals) != 1 {
		return ""
	}
	if t, ok := tag.vals["text"]; ok && t.str != "" {
		return t.str
	}
	return ""
}
