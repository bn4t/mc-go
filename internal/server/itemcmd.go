package server

import (
	"sort"
	"strconv"
	"strings"

	"mc-go/internal/nbt"
	"mc-go/internal/world"
)

// /item replace moves item stacks into slots by name: the slot registry
// (container.N, inventory.N, hotbar.N, enderchest.N, armor.*, weapon.*,
// player.cursor, player.crafting.N, horse.N) measured off the real server
// into internal/server/testdata/vanilla-26.2/item_slots.tsv, and the
// replies around it pinned by TestItemCommandParity.
//
// The registry maps every name to one global index, and each target
// decides which indices it has. The numbered families alias: hotbar.N is
// container.N (both index N), and inventory.N is container.9+N. A block
// takes an index below its slot count, so a chest takes hotbar.0 (index
// 0) and inventory.0 (index 9) but not inventory.26 (index 35), and a
// furnace takes hotbar.2 (index 2) but not hotbar.3 (index 3) or
// inventory.0 (index 9). A player takes 0-35 (hotbar and main), the hands
// and armor, its ender chest, the cursor, and the 2x2 grid - the horse
// names alias the grid (horse.0 is player.crafting.0, both index 500).
// container.36-53 and horse.4-14 are known names the player does not
// have: writing one fails with no_changed naming the item, reading one
// as a from-source fails with source.no_such_slot, and modifying one
// fails with no_changes naming only the slot.

// Global slot indices, the numbers the real server reports for slots a
// target does not have.
const (
	itemSlotMainhand = 98
	itemSlotOffhand  = 99
	itemSlotFeet     = 100
	itemSlotLegs     = 101
	itemSlotChest    = 102
	itemSlotHead     = 103
	itemSlotBody     = 105
	itemSlotSaddle   = 106
	itemSlotCursor   = 499
)

// parseItemSlot maps a slot name to its global index. Names outside the
// registry - unknown families, missing or extra index parts, or an index
// past the family's range - fail, which the command reports as
// slot.unknown with the cursor past the name.
func parseItemSlot(tok string) (int32, bool) {
	numbered := func(prefix string, lo, hi, base int32) (int32, bool) {
		s, ok := strings.CutPrefix(tok, prefix)
		if !ok {
			return 0, false
		}
		if s == "" {
			return 0, false
		}
		for i := 0; i < len(s); i++ {
			if s[i] < '0' || s[i] > '9' {
				return 0, false
			}
		}
		n, err := strconv.Atoi(s)
		if err != nil || n < int(lo) || n > int(hi) {
			return 0, false
		}
		return base + int32(n), true
	}
	if id, ok := numbered("container.", 0, 53, 0); ok {
		return id, true
	}
	if id, ok := numbered("inventory.", 0, 26, 9); ok {
		return id, true
	}
	if id, ok := numbered("hotbar.", 0, 8, 0); ok {
		return id, true
	}
	if id, ok := numbered("enderchest.", 0, 26, 200); ok {
		return id, true
	}
	if id, ok := numbered("player.crafting.", 0, 3, 500); ok {
		return id, true
	}
	if id, ok := numbered("horse.", 0, 14, 500); ok {
		return id, true
	}
	switch tok {
	case "weapon.mainhand":
		return itemSlotMainhand, true
	case "weapon.offhand":
		return itemSlotOffhand, true
	case "armor.feet":
		return itemSlotFeet, true
	case "armor.legs":
		return itemSlotLegs, true
	case "armor.chest":
		return itemSlotChest, true
	case "armor.head":
		return itemSlotHead, true
	case "armor.body":
		return itemSlotBody, true
	case "saddle":
		return itemSlotSaddle, true
	case "player.cursor":
		return itemSlotCursor, true
	}
	return 0, false
}

// normalizeItemName applies vanilla's default namespace: a bare name is
// minecraft:'s, anything with a colon is taken as written.
func normalizeItemName(tok string) string {
	if strings.Contains(tok, ":") {
		return tok
	}
	return "minecraft:" + tok
}

// isNSChar reports whether c continues an id namespace.
func isNSChar(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= '0' && c <= '9' ||
		c == '_' || c == '.' || c == '-'
}

// isPathChar reports whether c continues an id path.
func isPathChar(c byte) bool {
	return isNSChar(c) || c == '/'
}

// idPrefix reads what vanilla's id readers take before they stop: a
// namespace, one colon, and a path. Anything from the first other
// character on is not part of the id, so STONE reads as nothing and
// stONE as st.
func idPrefix(tok string) string {
	i := 0
	for i < len(tok) && isNSChar(tok[i]) {
		i++
	}
	if i < len(tok) && tok[i] == ':' {
		j := i + 1
		for j < len(tok) && isPathChar(tok[j]) {
			j++
		}
		return tok[:j]
	}
	return tok[:i]
}

// echoItemID renders the id a failed lookup reports: the default
// namespace when none was read, and only what was read. foo:BAR fails
// as foo:, foO:bar as minecraft:fo, and a bare STONE as minecraft:.
func echoItemID(prefix string) string {
	if ns, path, ok := strings.Cut(prefix, ":"); ok {
		if ns == "" {
			ns = "minecraft"
		}
		return ns + ":" + path
	}
	if prefix == "" {
		return "minecraft:"
	}
	return "minecraft:" + prefix
}

// shortItemName strips the minecraft: prefix the rest of the server
// stores items under.
func shortItemName(full string) string {
	return strings.TrimPrefix(full, "minecraft:")
}

// parseItemCount reads the count after an item: 1-99, defaulting to one
// when omitted. Vanilla's integer reader takes digits with an optional
// leading minus and nothing else.
func parseItemCount(tok string) (int32, bool) {
	s := strings.TrimPrefix(tok, "-")
	if s == "" {
		return 0, false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
	}
	n, err := strconv.Atoi(tok)
	if err != nil {
		return 0, false
	}
	return int32(n), true
}

// Player /item commands check the effective equipment slot. The
// allowed-entity filter is for using the item, so a command can put
// horse gear on a player. Hands and the head accept arbitrary items.
func playerEquipmentAccepts(id int32, it ItemStack) bool {
	var slot string
	switch id {
	case itemSlotChest:
		slot = "chest"
	case itemSlotLegs:
		slot = "legs"
	case itemSlotFeet:
		slot = "feet"
	case itemSlotSaddle:
		slot = "saddle"
	case itemSlotBody:
		slot = "body"
	default:
		return true
	}
	spec, ok := it.equipment()
	return ok && spec.Slot == slot
}

// playerSlotValid reports whether a global index names a slot the player
// has: 0-35 (hotbar and main), hands, armor, saddle, the ender chest, the
// cursor, and the 2x2 grid aliased as horse.0-3.
func playerSlotValid(id int32) bool {
	switch {
	case id >= 0 && id <= 35:
		return true
	case id >= itemSlotMainhand && id <= itemSlotHead:
		return true
	case id == itemSlotBody || id == itemSlotSaddle:
		return true
	case id >= 200 && id <= 226:
		return true
	case id == itemSlotCursor:
		return true
	case id >= 500 && id <= 503:
		return true
	}
	return false
}

// entityMainSlot maps a global main-storage index to the session's
// inventory: 0-8 are the hotbar, which lives at the window's hotbar
// slots, and 9-35 are the main storage, which lines up directly.
func entityMainSlot(id int32) int16 {
	if id < 9 {
		return int16(slotHotbarStart + id)
	}
	return int16(id)
}

// commandSlotLocked maps a player's command index to storage and, if
// visible there, the corresponding inventory menu slot. The caller holds
// invMu for the lifetime of the returned pointer.
func (sess *Session) commandSlotLocked(id int32) (*ItemStack, int16) {
	var slot int16
	switch {
	case id >= 0 && id <= 35:
		slot = entityMainSlot(id)
	case id == itemSlotMainhand:
		slot = invSlotForHotbar(sess.held.Load())
	case id == itemSlotOffhand:
		slot = slotOffhand
	case id >= itemSlotFeet && id <= itemSlotHead:
		slot = slotArmorStart + int16(itemSlotHead-id)
	case id == itemSlotBody:
		return &sess.bodyArmor, -1
	case id == itemSlotSaddle:
		return &sess.saddle, -1
	case id >= 200 && id <= 226:
		return &sess.ender[id-200], -1
	case id == itemSlotCursor:
		return &sess.carried, -1
	case id >= 500 && id <= 503:
		slot = slotCraftStart + int16(id-500)
	default:
		return nil, -1
	}
	return &sess.inv[slot], slot
}

func readEntitySlot(sess *Session, id int32) (ItemStack, bool) {
	sess.invMu.RLock()
	defer sess.invMu.RUnlock()
	if item, _ := sess.commandSlotLocked(id); item != nil {
		return *item, true
	}
	return ItemStack{}, false
}

// Report whether the write targeted the player's own inventory. Equipment
// changes seen by other players still use the regular equipment broadcast.
func (s *Server) writeEntitySlot(sess *Session, id int32, st ItemStack) bool {
	var updates inventoryCommandUpdates
	sess.invMu.Lock()
	item, slot := sess.commandSlotLocked(id)
	if item == nil {
		sess.invMu.Unlock()
		return false
	}
	old := *item
	*item = st
	if !menuRemoteStackEqual(old, st) {
		updates.record(id, slot, old)
	}
	if slot >= slotCraftStart && slot < slotArmorStart {
		// A direct grid assignment refreshes the result on both the
		// grid write and its changed notification, even on a repeat.
		result := sess.refreshPlayerCraftLocked()
		updates.previews = []ItemStack{result, result}
	}
	sess.invMu.Unlock()
	s.broadcastCommandInventory(sess, updates)
	inventory := slot >= slotArmorStart
	if inventory {
		s.fireInventoryChanged(sess)
	}
	return inventory
}

// itemDisplayKey is the translation key an item's brackets name it by:
// a BlockItem takes its block's key, anything else its item key.
// itemKeyOverBlock is the same-name set whose item keeps the item
// key anyway — ItemNameBlockItems and plain Items sharing a block's
// name (the lang table has both keys for exactly these).
var itemKeyOverBlock = map[string]bool{
	"wheat": true, "nether_wart": true, "pitcher_plant": true,
	"resin_clump": true,
}

func itemDisplayKey(full string) string {
	name := shortItemName(full)
	// Empty ItemStacks use AirBlock's translation despite having no BlockItem mapping.
	if name == "air" {
		return "block.minecraft.air"
	}
	if !itemKeyOverBlock[name] {
		if id, ok := world.ItemID(name); ok {
			if _, ok2 := world.ItemBlockState(id); ok2 {
				return "block.minecraft." + name
			}
		}
	}
	return "item.minecraft." + name
}

// itemBrackets renders a stack as vanilla's ItemStack.getDisplayName:
// the hover name wrapped in chat.square_brackets, the outer carrying
// the effective rarity's color and a show_item hover (count when it
// is not one). A custom_name replaces the translate key and styles
// the inner name italic. Air has neither color nor hover.
func itemBrackets(st ItemStack) component {
	var inner any = component{extra: []component{{translate: itemDisplayKey("minecraft:air")}}, text: ""}
	if st.Empty() {
		return component{translate: "chat.square_brackets", with: []any{inner}}
	}
	full := "minecraft:" + shortItemName(mustItemName(st.ID))
	// A custom name makes the wrapping component italic; retain a
	// structured name's NBT rather than displaying its SNBT source.
	if st.Name != "" {
		if value, ok := componentNBTValue(st.Name, st.NameComp).(map[string]any); ok {
			inner = map[string]any{"text": "", "italic": int8(1), "extra": nbt.List{Elem: nbt.TagCompound, Items: []any{value}}}
		} else {
			inner = component{extra: []component{componentFromStored(st.Name, st.NameComp)}, italic: true, text: ""}
		}
	} else {
		inner = component{extra: []component{{translate: itemDisplayKey(full)}}, text: ""}
	}
	hover := map[string]any{"action": "show_item", "id": full}
	if st.Count != 1 {
		hover["count"] = st.Count
	}
	if comps := stackHoverComponents(st); comps != nil {
		hover["components"] = comps
	}
	return component{
		color:     rarityColor(stackRarity(st)),
		hover:     hover,
		translate: "chat.square_brackets",
		with:      []any{inner},
	}
}

// stackRarity is ItemStack.getRarity: the base component value, bumped
// one rarity step while the item carries enchantments (an
// enchanted_book's stored_enchantments do not count — isEnchanted
// reads the enchantments component).
func stackRarity(st ItemStack) string {
	r := itemRarity[shortItemName(mustItemName(st.ID))]
	if r == "" {
		r = "common"
	}
	if st.Ench == "" {
		return r
	}
	switch r {
	case "common", "uncommon":
		return "rare"
	case "rare":
		return "epic"
	}
	return r
}

// rarityColor maps a rarity name to its ChatFormatting color.
func rarityColor(r string) string {
	switch r {
	case "uncommon":
		return "yellow"
	case "rare":
		return "aqua"
	case "epic":
		return "light_purple"
	}
	return "white"
}

// stackHoverComponents is the show_item hover's components map — the
// item's non-default component values in codec form, which is what the
// client's tooltip renders. Only the components mc-go models appear:
// enchantments flatten to {name: level} ints, custom_name and potion
// contents to their value fields, damage/repair_cost to ints.
func stackHoverComponents(st ItemStack) map[string]any {
	m := map[string]any{}
	st.addHiveAndBlockStateComponents(m)
	if st.Name != "" {
		m["minecraft:custom_name"] = componentNBTValue(st.Name, st.NameComp)
	}
	if data := st.BlockEntityData.compound(); data != nil {
		data["id"] = st.BlockEntityData.Type
		m[blockEntityComponent] = data
	}
	if st.BucketEntity != "" {
		m["minecraft:bucket_entity_data"] = bucketEntityDataNBT(st.BucketEntity)
	}
	if st.SalmonSize != "" {
		m["minecraft:salmon/size"] = st.SalmonSize
	}
	if st.AxolotlVariant != "" {
		m["minecraft:axolotl/variant"] = st.AxolotlVariant
	}
	if st.TropicalPattern != "" {
		m["minecraft:tropical_fish/pattern"] = st.TropicalPattern
	}
	if st.TropicalBaseColor != "" {
		m["minecraft:tropical_fish/base_color"] = st.TropicalBaseColor
	}
	if st.TropicalPatternColor != "" {
		m["minecraft:tropical_fish/pattern_color"] = st.TropicalPatternColor
	}
	if st.Ench != "" {
		ench := map[string]any{}
		for _, pair := range strings.Split(st.Ench, ",") {
			name, level, _ := strings.Cut(pair, ":")
			if n, err := strconv.Atoi(level); err == nil {
				ench["minecraft:"+name] = int32(n)
			}
		}
		if len(ench) > 0 {
			m["minecraft:enchantments"] = ench
		}
	}
	st.addLimitsTo(m)
	st.Glider.addToComponents(m)
	st.Weapon.addToComponents(m)
	st.UseCooldown.addToComponents(m)
	if st.RepairCostRemoved {
		m["!minecraft:repair_cost"] = map[string]any{}
	} else if st.RepairCost != 0 {
		m["minecraft:repair_cost"] = st.RepairCost
	}
	if st.Bundle != "" {
		m["minecraft:bundle_contents"] = bundleContentsNBT(st)
	}
	if st.PotionScaleSet {
		m["minecraft:potion_duration_scale"] = st.PotionScale
	}
	if st.Potion != "" || st.PotionExtra != "" {
		m["minecraft:potion_contents"] = potionContentsValue(st)
	}
	if st.BookWritableRemoved {
		m["!minecraft:writable_book_content"] = map[string]any{}
	}
	if v := bookContentNBT(st, false); v != nil {
		m["minecraft:writable_book_content"] = v
	}
	if v := bookContentNBT(st, true); v != nil {
		m["minecraft:written_book_content"] = v
	}
	if st.Profile != "" {
		m[itemProfileComponent] = st.Profile.compound()
	}
	if st.NoteBlockSound != "" {
		m[noteBlockSoundComponent] = st.NoteBlockSound
	}
	if len(m) == 0 {
		return nil
	}
	return m
}

// mustItemName maps an item id back to its short name; id 0 is air.
func mustItemName(id int32) string {
	if name, ok := world.ItemName(id); ok {
		return name
	}
	return "air"
}

// entityTargetComponent renders an /item entity target the way the real
// server's replies name it: the player's name, clickable to message
// them, hovering their entity id.
func (s *Server) entityTargetComponent(sess *Session) component {
	name := sess.getName()
	u := sess.getUUID()
	c := component{
		insertion: name,
		hover: map[string]any{
			"action": "show_entity",
			"id":     "minecraft:player",
			"name":   name,
			"uuid": []int32{
				int32(u[0])<<24 | int32(u[1])<<16 | int32(u[2])<<8 | int32(u[3]),
				int32(u[4])<<24 | int32(u[5])<<16 | int32(u[6])<<8 | int32(u[7]),
				int32(u[8])<<24 | int32(u[9])<<16 | int32(u[10])<<8 | int32(u[11]),
				int32(u[12])<<24 | int32(u[13])<<16 | int32(u[14])<<8 | int32(u[15]),
			},
		},
	}
	// getDisplayName: a teamless player is just their name; a teamed
	// player wraps it in the team's empty prefix/suffix siblings.
	if s.teamOf(name) != nil {
		c.extra = []component{{text: ""}, {text: name}, {text: ""}}
	} else {
		c.text = name
	}
	c.click = "/tell " + name + " "
	return c
}

// noChangedItem is the failure the real server answers a slot write the
// target refuses with: the item it would have held, and the slot's
// global index.
func noChangedItem(st ItemStack, id int32) component {
	return commandError("commands.item.target.no_changed.known_item",
		itemBrackets(st), nestedCompound{key: "", value: id})
}

// noUnchangedSlot is the failure a modify the target refuses gets: it
// names only the slot, a bare number where replace wraps an item.
func noUnchangedSlot(id int32) component {
	return commandError("commands.item.target.no_changes", id)
}

// Token positions count the command name as zero in both item forms.
func (s *Server) runItem(player string, args []string) reply {
	if len(args) == 0 {
		return errTokenEnd("command.unknown.command", 0)
	}
	switch args[0] {
	case "replace", "modify":
		if len(args) < 2 {
			return errTokenEnd("command.unknown.command", 1)
		}
		if args[1] != "block" && args[1] != "entity" {
			return errToken("command.unknown.argument", 2)
		}
		if args[0] == "modify" {
			return s.runItemModify(player, args)
		}
		return s.runItemReplace(player, args)
	}
	return errToken("command.unknown.argument", 1)
}

// itemBlockPos parses the three coordinates of a block target, resolved
// against the command source frame for caret triples and the sender for
// ordinary integer/~ syntax.
func (s *Server) itemBlockPos(player string, args []string) (x, y, z int, bad *reply) {
	if pos, r, local := s.commandLocalBlockPos(player, args[2:], 3); local {
		if r != nil {
			return 0, 0, 0, r
		}
		return pos.X, pos.Y, pos.Z, nil
	}
	px, py, pz := s.baseBlockPos(player)
	vals := []int{px, py, pz}
	for i := 0; i < 3; i++ {
		v, err := parseCoord(args[2+i], vals[i])
		if err != nil {
			r := errToken("parsing.int.expected", 3+i)
			return 0, 0, 0, &r
		}
		vals[i] = v
	}
	return vals[0], vals[1], vals[2], nil
}

// runItemModify parses an `item modify` target and slot, then the
// modifier: without data packs no modifier id exists, and inline NBT
// parses as a loot function to apply. Block form tokens: modifier is
// args[6] (token 7); entity form: args[4] (token 5).
func (s *Server) runItemModify(player string, args []string) reply {
	slotArg, modArg, modTok := 5, 6, 7
	if args[1] == "entity" {
		slotArg, modArg, modTok = 3, 4, 5
	}
	var targets []*dataEntity
	if args[1] == "block" {
		if len(args) < 6 {
			return errTokenEnd("command.unknown.command", len(args))
		}
		if _, _, _, bad := s.itemBlockPos(player, args); bad != nil {
			return *bad
		}
	} else {
		if len(args) < 4 {
			return errTokenEnd("command.unknown.command", len(args))
		}
		tg, rep := s.selectDataEntities(s.findSessionByName(player), args[2], 2, false, nil)
		if rep != nil {
			return *rep
		}
		if len(tg) == 0 {
			return componentReply(commandError("argument.entity.notfound.entity"))
		}
		targets = tg
	}
	if _, ok := parseItemSlot(args[slotArg]); !ok {
		return errTokenEnd("slot.unknown", slotArg+1, args[slotArg])
	}
	if len(args) <= modArg {
		return errTokenEnd("command.unknown.command", len(args))
	}
	if r, ok := s.parseItemModifier(args[modArg], modTok); !ok {
		return r
	}
	if len(args) > modArg+1 {
		return errToken("command.unknown.argument", modTok+1)
	}
	d := s.dimOf(player)
	if args[1] == "block" {
		x, y, z, bad := s.itemBlockPos(player, args)
		if bad != nil {
			return *bad
		}
		pos := world.Pos{X: x, Y: y, Z: z}
		st, r, ok := s.readItemBlock(d, pos, mustParseItemSlot(args[slotArg]))
		if !ok {
			return r
		}
		if worn, ok := applySetDamage(args[modArg], st); ok && worn != st {
			s.writeItemBlock(d, pos, mustParseItemSlot(args[slotArg]), worn)
			st = worn
		}
		return opsEchoReply(translatable("commands.item.block.set.success",
			nestedCompound{key: "", value: int32(x)},
			nestedCompound{key: "", value: int32(y)},
			nestedCompound{key: "", value: int32(z)},
			itemBrackets(st)))
	}
	id := mustParseItemSlot(args[slotArg])
	// Report no_changes when no target provides this slot.
	applied := 0
	var single *dataEntity
	var lastSt ItemStack
	for _, d := range targets {
		st, ok := s.itemRead(d, id)
		if !ok {
			continue
		}
		if worn, wok := applySetDamage(args[modArg], st); wok && worn != st {
			s.itemWrite(d, id, worn)
			st = worn
		}
		applied++
		single = d
		lastSt = st
	}
	if applied == 0 {
		return componentReply(noUnchangedSlot(id))
	}
	if applied == 1 {
		return opsEchoReply(translatable("commands.item.entity.set.success.single",
			single.nameComp(), itemBrackets(lastSt)))
	}
	return opsEchoReply(translatable("commands.item.entity.set.success.multiple",
		int32(applied), itemBrackets(lastSt)))
}

// A set_damage number is the fraction of durability to retain. Both
// the remaining fraction and the new wear use single precision. For
// example, retaining 0.8 of a 250-use tool leaves 49 points of wear.
// The bool reports application, including a valid edit that preserves
// the original stack. Callers compare values before writing a slot.
func applySetDamage(tok string, st ItemStack) (ItemStack, bool) {
	limit, wears := st.wearLimit()
	if st.Empty() || !wears || tok == "" {
		return st, false
	}
	var functions []*snbtTag
	switch tok[0] {
	case '{':
		f, _, err := parseSNBTCompound(tok, 0)
		if err != nil {
			return st, false
		}
		functions = []*snbtTag{f}
	case '[':
		fs, _, err := parseSNBTList(tok, 0)
		if err != nil {
			return st, false
		}
		functions = fs.items
	default:
		return st, false
	}
	applied := false
	for _, f := range functions {
		fn := f.vals["function"]
		if fn == nil || strings.TrimPrefix(fn.str, "minecraft:") != "set_damage" {
			continue
		}
		if cond := f.vals["conditions"]; cond != nil && (cond.kind != snbtList || len(cond.items) != 0) {
			continue
		}
		n := f.vals["damage"]
		if n != nil && n.kind == snbtCompound {
			kind := n.vals["type"]
			if kind == nil || strings.TrimPrefix(kind.str, "minecraft:") != "constant" {
				continue
			}
			n = n.vals["value"]
		}
		if n == nil || n.kind != snbtNumber {
			continue
		}
		fraction := float32(snbtNum(n))
		if int8(snbtNum(f.vals["add"])) != 0 {
			fraction += 1 - float32(min(limit, max(0, st.Damage)))/float32(limit)
		}
		wear := (1 - min(float32(1), max(float32(0), fraction))) * float32(limit)
		// The largest positive int rounds up to 2^31 as a float.
		st.setDamageValue(int32(min(int64(limit), int64(wear))))
		applied = true
	}
	return st, applied
}

// mustParseItemSlot maps a slot token already parsed successfully.
func mustParseItemSlot(tok string) int32 {
	id, _ := parseItemSlot(tok)
	return id
}

// Parse the modifier on item modify or after a copy source. Check the
// registry and inline forms before looking up the source stack.
func (s *Server) parseItemModifier(tok string, tokNum int) (reply, bool) {
	if prefix := idPrefix(tok); prefix != "" {
		echo := echoItemID(prefix)
		if prefix == tok {
			return errTokenEnd("argument.resource_or_id.no_such_element", tokNum,
				echo, "minecraft:item_modifier"), false
		}
		return errTokenOff("argument.resource_or_id.no_such_element", tokNum,
			len(prefix), echo, "minecraft:item_modifier"), false
	}
	if strings.HasPrefix(tok, "{") {
		return s.parseCompoundModifier(tok, tokNum)
	}
	if strings.HasPrefix(tok, "[") {
		return s.parseListModifier(tok, tokNum)
	}
	// Neither an id nor a tag: the reader reports both failures at the
	// end, as EXTRA shows.
	return errTokenEnd("argument.resource_or_id.failed_to_parse", tokNum,
		`Failed to parse either. First: Not a map: "`+tok+`"; Second: Not a list: "`+tok+`"`), false
}

// modEither wraps a bare compound's modifier failure the way the real
// server's resource-or-nbt reader does: it tried the token as a
// modifier and as a list, and names both failures.
func modEither(first, canon string) string {
	return "Failed to parse either. First: " + first + "; Second: Not a list: " + canon
}

// modFunctionID resolves a modifier's function value against the loot
// function registry. It returns the failure's bare message: the caller
// wraps it for a bare compound and reports it bare for a list element.
func modFunctionID(fn *snbtTag) string {
	if fn.kind != snbtString {
		return "Not a string"
	}
	name := strings.TrimPrefix(fn.str, "minecraft:")
	if !lootFunctionTypes[name] {
		return "Unknown registry key in ResourceKey[minecraft:root / minecraft:loot_function_type]: " + fn.str
	}
	return ""
}

// modResolveID reports a modifier compound's unknown string function
// id at the value's end, which is where the real server points when the
// id read fine but the registry does not hold it. Deeper levels stay
// data: only the modifier's own compound resolves.
func modResolveID(c *snbtTag) (msg string, pos int, has bool) {
	fn, ok := c.vals["function"]
	if !ok || fn.kind != snbtString {
		return "", 0, false
	}
	if msg := modFunctionID(fn); msg != "" {
		return msg, fn.end, true
	}
	return "", 0, false
}

// Validate modeled fields after the function ID has resolved. The
// compound and list forms report different error contexts.
func modApplyError(c *snbtTag) string {
	fn, ok := c.vals["function"]
	if !ok {
		return "No key function in MapLike[" + snbtCanon(c) + "]"
	}
	if fn.kind != snbtString {
		return "Not a string"
	}
	name := strings.TrimPrefix(fn.str, "minecraft:")
	if name == "set_damage" {
		n := c.vals["damage"]
		if n == nil {
			return "No key damage in MapLike[" + snbtCanon(c) + "]"
		}
		if n.kind != snbtNumber && n.kind != snbtCompound {
			bad := "Not a map: " + snbtCanon(n)
			return "Failed to parse either. First: Not a number; Second: Failed to parse either. First: " + bad + "; Second: " + bad
		}
	}
	if name == "set_count" {
		if _, ok := c.vals["count"]; !ok {
			return "No key count in MapLike[" + snbtCanon(c) + "]"
		}
	}
	return ""
}

// modElementError decodes one list-element compound: an unknown string
// id points at the value's end, everything else at the token's end.
func modElementError(el *snbtTag) (msg string, mid bool, pos int) {
	if m, p, has := modResolveID(el); has {
		return m, true, p
	}
	if m := modApplyError(el); m != "" {
		return m, false, 0
	}
	return "", false, 0
}

// parseCompoundModifier parses a bare-compound modifier: grammar
// failures point into the token, semantic ones come wrapped.
func (s *Server) parseCompoundModifier(tok string, tokNum int) (reply, bool) {
	c, next, lerr := parseSNBTCompound(tok, 0)
	if lerr != nil {
		return snbtReply(tokNum, tok, lerr), false
	}
	// Junk past a closed compound is ignored: {}y decodes the {} part
	// and fails on it, pointing past what it read.
	if msg, pos, has := modResolveID(c); has {
		return errTokenOffReply(tokNum, tok, pos,
			modEither(msg, snbtCanon(c))), false
	}
	if fn := c.vals["function"]; fn != nil && strings.TrimPrefix(fn.str, "minecraft:") == "set_damage" {
		if add := c.vals["add"]; add != nil && add.kind != snbtNumber {
			return errTokenOffReply(tokNum, tok, next, "Not a number"), false
		}
	}
	if msg := modApplyError(c); msg != "" {
		return errTokenOffReply(tokNum, tok, next,
			modEither(msg, snbtCanon(c))), false
	}
	return reply{}, true
}

// parseListModifier parses a list modifier: the empty list applies
// zero functions, and each element decodes like a bare compound but
// reports its failure bare. Elements apply last to first, which is the
// order the real server joins their failures in.
func (s *Server) parseListModifier(tok string, tokNum int) (reply, bool) {
	l, next, lerr := parseSNBTList(tok, 0)
	if lerr != nil {
		return snbtReply(tokNum, tok, lerr), false
	}
	if next != len(tok) {
		// Junk past a closed list wants the end of the argument: []x
		// ends wanting command.expected.separator past the bracket.
		return errTokenOff("command.expected.separator", tokNum, next), false
	}
	if len(l.items) == 0 {
		return reply{}, true
	}
	type modFail struct {
		msg string
		mid bool
		pos int
	}
	var fails []modFail
	for i := len(l.items) - 1; i >= 0; i-- {
		el := l.items[i]
		if el.kind != snbtCompound {
			fails = append(fails, modFail{msg: "Not a map: " + snbtCanon(el)})
			continue
		}
		if msg, mid, pos := modElementError(el); msg != "" {
			fails = append(fails, modFail{msg: msg, mid: mid, pos: pos})
		}
	}
	if len(fails) == 1 && fails[0].mid {
		return errTokenOffReply(tokNum, tok, fails[0].pos, fails[0].msg), false
	}
	if len(fails) > 0 {
		msgs := make([]string, 0, len(fails))
		for _, f := range fails {
			msgs = append(msgs, f.msg)
		}
		return errTokenEnd("argument.resource_or_id.failed_to_parse", tokNum,
			strings.Join(msgs, "; ")), false
	}
	return reply{}, true
}

// snbtReply renders a grammar failure at its token offset: the end of
// the token when the input ran out there, else past the prefix read.
func snbtReply(tokNum int, tok string, lerr *snbtError) reply {
	if lerr.pos >= len(tok) {
		return errTokenEnd(lerr.key, tokNum, lerr.with...)
	}
	return errTokenOff(lerr.key, tokNum, lerr.pos, lerr.with...)
}

// errTokenOffReply reports a semantic failure at an absolute token
// offset: the end of the token there, else past the prefix read.
func errTokenOffReply(tokNum int, tok string, pos int, with ...any) reply {
	if pos >= len(tok) {
		return errTokenEnd("argument.resource_or_id.failed_to_parse", tokNum, with...)
	}
	return errTokenOff("argument.resource_or_id.failed_to_parse", tokNum, pos, with...)
}

// itemSource is one end of a from-variant: a block position or an entity
// target plus a parsed slot index.
type itemSource struct {
	block   bool
	x, y, z int
	target  *dataEntity
	slot    int32
}

// parseItemSource parses the source after a `from`: args[at] is the
// kind token (token at+1). It returns the token after the source.
func (s *Server) parseItemSource(player string, args []string, at int) (itemSource, int, reply, bool) {
	var src itemSource
	if at >= len(args) {
		return src, 0, errTokenEnd("command.unknown.command", len(args)), false
	}
	switch args[at] {
	case "block":
		if len(args) < at+5 {
			return src, 0, errTokenEnd("command.unknown.command", len(args)), false
		}
		var vals [3]int
		if pos, r, local := s.commandLocalBlockPos(player, args[at+1:], at+2); local {
			if r != nil {
				return src, 0, *r, false
			}
			vals = [3]int{pos.X, pos.Y, pos.Z}
		} else {
			px, py, pz := s.baseBlockPos(player)
			vals = [3]int{px, py, pz}
			for i := 0; i < 3; i++ {
				v, err := parseCoord(args[at+1+i], vals[i])
				if err != nil {
					return src, 0, errToken("parsing.int.expected", at+2+i), false
				}
				vals[i] = v
			}
		}
		id, ok := parseItemSlot(args[at+4])
		if !ok {
			return src, 0, errTokenEnd("slot.unknown", at+5, args[at+4]), false
		}
		src = itemSource{block: true, x: vals[0], y: vals[1], z: vals[2], slot: id}
		return src, at + 5, reply{}, true
	case "entity":
		if len(args) < at+3 {
			return src, 0, errTokenEnd("command.unknown.command", len(args)), false
		}
		tg, rep := s.selectDataEntities(s.findSessionByName(player), args[at+1], at+1, true, nil)
		if rep != nil {
			return src, 0, *rep, false
		}
		if len(tg) == 0 {
			return src, 0, componentReply(commandError("argument.entity.notfound.entity")), false
		}
		id, ok := parseItemSlot(args[at+2])
		if !ok {
			return src, 0, errTokenEnd("slot.unknown", at+3, args[at+2]), false
		}
		src = itemSource{target: tg[0], slot: id}
		return src, at + 3, reply{}, true
	}
	return src, 0, errToken("command.unknown.argument", at+1), false
}

// runItemReplace parses an `item replace` target and a with/from source,
// then runs it.
func (s *Server) runItemReplace(player string, args []string) reply {
	if args[1] == "block" {
		if len(args) < 6 {
			return errTokenEnd("command.unknown.command", len(args))
		}
		x, y, z, bad := s.itemBlockPos(player, args)
		if bad != nil {
			return *bad
		}
		id, ok := parseItemSlot(args[5])
		if !ok {
			return errTokenEnd("slot.unknown", 6, args[5])
		}
		if len(args) < 7 {
			return errTokenEnd("command.unknown.command", 6)
		}
		d := s.dimOf(player)
		pos := world.Pos{X: x, Y: y, Z: z}
		switch args[6] {
		case "with":
			st, r, ok := s.parseItemStack(args, 8)
			if !ok {
				return r
			}
			return s.writeItemBlock(d, pos, id, st)
		case "from":
			src, next, r, ok := s.parseItemSource(player, args, 7)
			if !ok {
				return r
			}
			if len(args) > next {
				// A token after the source parses as a modifier, the
				// same one item modify takes.
				if r, ok := s.parseItemModifier(args[next], next+1); !ok {
					return r
				}
				if len(args) > next+1 {
					return errToken("command.unknown.argument", next+2)
				}
			}
			st, r, ok := s.readItemSource(d, src)
			if !ok {
				return r
			}
			if len(args) > next {
				st, _ = applySetDamage(args[next], st)
			}
			return s.writeItemBlock(d, pos, id, st)
		}
		return errToken("command.unknown.argument", 7)
	}
	if len(args) < 4 {
		return errTokenEnd("command.unknown.command", len(args))
	}
	sender := s.findSessionByName(player)
	targets, rep := s.selectDataEntities(sender, args[2], 2, false, nil)
	if rep != nil {
		return *rep
	}
	if len(targets) == 0 {
		return componentReply(commandError("argument.entity.notfound.entity"))
	}
	id, ok := parseItemSlot(args[3])
	if !ok {
		return errTokenEnd("slot.unknown", 4, args[3])
	}
	if len(args) < 5 {
		return errTokenEnd("command.unknown.command", 4)
	}
	switch args[4] {
	case "with":
		st, r, ok := s.parseItemStack(args, 6)
		if !ok {
			return r
		}
		// The stack's own cap is a parse-time failure on the real
		// server: it fires before any target's slot is consulted.
		if !st.Empty() && st.Count > st.stackLimit() {
			return componentReply(overstackedItem(st))
		}
		return s.writeItemTargets(targets, id, st)
	case "from":
		src, next, r, ok := s.parseItemSource(player, args, 5)
		if !ok {
			return r
		}
		if len(args) > next {
			// A token after the source parses as a modifier, the
			// same one item modify takes.
			if r, ok := s.parseItemModifier(args[next], next+1); !ok {
				return r
			}
			if len(args) > next+1 {
				return errToken("command.unknown.argument", next+2)
			}
		}
		d := s.dimOf(player)
		st, r, ok := s.readItemSource(d, src)
		if !ok {
			return r
		}
		if len(args) > next {
			st, _ = applySetDamage(args[next], st)
		}
		return s.writeItemTargets(targets, id, st)
	}
	return errToken("command.unknown.argument", 5)
}

// parseItemStack parses the item and optional count after a `with` whose
// item token sits at token itemTok. The stack's own cap is checked here,
// before any target is touched: an oversized stack fails naming the cap
// even where the target has no such slot. Air takes the same path with
// a cap of one, so `air 5` is refused while `air 1` clears the slot.
func (s *Server) parseItemStack(args []string, itemTok int) (ItemStack, reply, bool) {
	return s.parseItemStackMode(args, itemTok, false)
}

// parseItemStackMode parses the item token + count. giveMode lifts
// the count cap to vanilla /give's rules: the argument is a bare
// integer(1) and GiveCommand rejects only count > 100 * maxStackSize
// (toomanyitems) — bigger counts split into max-sized stacks instead
// of the /item overstacked error.
func (s *Server) parseItemStackMode(args []string, itemTok int, giveMode bool) (ItemStack, reply, bool) {
	ai := itemTok - 1 // args index of the item token
	if len(args) <= ai {
		return ItemStack{}, errTokenEnd("command.unknown.command", itemTok-1), false
	}
	tok := args[ai]
	var patchTok string
	var hasPatch bool
	if i := strings.IndexByte(tok, '['); i >= 0 {
		if !strings.HasSuffix(tok, "]") {
			return ItemStack{}, errToken("command.unknown.argument", itemTok), false
		}
		patchTok = tok[i+1 : len(tok)-1]
		tok = tok[:i]
		hasPatch = true
	}
	full := normalizeItemName(tok)
	id, ok := world.ItemID(shortItemName(full))
	if !ok {
		return ItemStack{}, errToken("argument.item.id.invalid", itemTok, echoItemID(idPrefix(tok))), false
	}
	var patch ItemStack
	if hasPatch {
		st, r, ok := parseItemPatchFor(s, patchTok, itemTok)
		if !ok {
			// A patch-relative cursor follows the item ID and opening '['.
			if r.fail != nil && r.fail.off > 0 {
				r.fail.off += len(tok) + 1
			}
			return ItemStack{}, r, false
		}
		patch = st
	}
	patch.ID = id
	patch.normalizeContainer()
	patch.normalizePotSides()
	patch.normalizeBees()
	patch.normalizeBlockState()
	patch.normalizeLimits()
	if patch.damageLimit() > 0 && patch.stackLimit() > 1 {
		return ItemStack{}, componentReply(commandError("arguments.item.malformed", "Item cannot be both damageable and stackable")), false
	}
	count := int32(1)
	if len(args) > ai+1 {
		n, ok := parseItemCount(args[ai+1])
		if !ok {
			return ItemStack{}, errToken("parsing.int.expected", itemTok+1), false
		}
		if n < 1 {
			return ItemStack{}, errToken("argument.integer.low", itemTok+1, int32(1), n), false
		}
		if n > 99 && !giveMode {
			return ItemStack{}, errToken("argument.integer.big", itemTok+1, int32(99), n), false
		}
		count = n
		if len(args) > ai+2 {
			return ItemStack{}, errToken("command.unknown.argument", itemTok+2), false
		}
	}
	if count > patch.stackLimit() && !giveMode {
		return ItemStack{}, componentReply(overstackedItem(patch)), false
	}
	if id == 0 {
		if giveMode {
			// An air grant reports the requested count but never creates a stack.
			return ItemStack{Count: count}, reply{}, true
		}
		return ItemStack{}, reply{}, true
	}
	patch.Count = count
	patch.normalizeWritableBook()
	patch.normalizeSwingAnimation()
	patch.normalizeWeapon()
	patch.normalizeUseCooldown()
	patch.normalizeEquippable()
	patch.normalizeGlider()
	patch.normalizeMapDecorations()
	return patch, reply{}, true
}

// itemEnchantmentMap canonicalizes the flat component map for both
// item construction and exact component predicates.
func itemEnchantmentMap(tag *snbtTag) (string, bool) {
	if tag.kind != snbtCompound {
		return "", false
	}
	parts := make([]string, 0, len(tag.vals))
	for name, level := range tag.vals {
		if level.kind != snbtNumber {
			return "", false
		}
		n, err := strconv.Atoi(strings.TrimRight(level.num, "bBsSiIlLfFdD"))
		if err != nil {
			return "", false
		}
		parts = append(parts, strings.TrimPrefix(name, "minecraft:")+":"+strconv.Itoa(n))
	}
	sort.Strings(parts)
	return strings.Join(parts, ","), true
}

// parseItemPatch decodes one component patch (the bracketed part of an
// item token): comma-separated component=value pairs, or `!name` to
// clear a component. Entries split on top-level commas only, so values
// holding commas inside {} or [] stay whole. Only the components mc-go
// models parse into the stack — damage and repair_cost numbers, a
// custom_name string; anything else fails the way vanilla's
// unknown-component error does rather than dropping the component and
// silently shipping a plainer item.
func parseItemPatch(patch string, tokNum int) (ItemStack, reply, bool) {
	return parseItemPatchFor(nil, patch, tokNum)
}

// Item commands resolve tag predicates against the active packs. Decoders
// without a running server use the built-in registry and item tags.
func parseItemPatchFor(s *Server, patch string, tokNum int) (ItemStack, reply, bool) {
	return parseItemPatchValues(s, patch, tokNum, nil)
}

// Nested templates already have parsed values. Use those tags directly
// so ordering of maps inside the component survives the template.
func parseItemPatchValues(s *Server, patch string, tokNum int, fields map[string]*snbtTag) (ItemStack, reply, bool) {
	var it ItemStack
	seenBlockEntity, seenRepairCost := false, false
	seenSingleton := make(map[string]bool)
	entryOffset := 0
	entries := splitComponents(patch)
	for _, entry := range entries {
		start := entryOffset
		entryOffset += len(entry) + 1
		start += len(entry) - len(strings.TrimLeft(entry, " \t\r\n"))
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		k, _, _ := strings.Cut(entry, "=")
		component := strings.TrimPrefix(strings.TrimPrefix(k, "!"), "minecraft:")
		if component == "writable_book_content" && (it.BookWritable != "" || it.BookWritableRemoved) {
			return ItemStack{}, componentReply(commandError("arguments.item.component.repeated", "minecraft:writable_book_content")), false
		}
		if component == "block_entity_data" {
			if seenBlockEntity {
				return ItemStack{}, componentReply(commandError("arguments.item.component.repeated", blockEntityComponent)), false
			}
			seenBlockEntity = true
		}
		switch component {
		case "max_stack_size", "max_damage", "damage", "unbreakable", "container", "container_loot", "lock", "block_state":
			if seenSingleton[component] {
				return ItemStack{}, componentReply(commandError("arguments.item.component.repeated", "minecraft:"+component)), false
			}
			seenSingleton[component] = true
		}
		if component == "repair_cost" {
			if seenRepairCost {
				return ItemStack{}, componentReply(commandError("arguments.item.component.repeated", "minecraft:repair_cost")), false
			}
			seenRepairCost = true
		}
		if component == "weapon" && (it.Weapon.Set || it.Weapon.Removed) {
			return ItemStack{}, componentReply(commandError("arguments.item.component.repeated", "minecraft:weapon")), false
		}
		if component == "glider" && it.Glider != 0 {
			return ItemStack{}, componentReply(commandError("arguments.item.component.repeated", "minecraft:glider")), false
		}
		if component == "equippable" && it.Equippable != "" {
			return ItemStack{}, componentReply(commandError("arguments.item.component.repeated", "minecraft:equippable")), false
		}
		if it.UseCooldown != (UseCooldownPatch{}) {
			if component == "use_cooldown" {
				// Duplicate keys fail at the component level without a command cursor.
				return ItemStack{}, componentReply(commandError("arguments.item.component.repeated", "minecraft:use_cooldown")), false
			}
		}
		if strings.HasPrefix(entry, "!") {
			switch strings.TrimPrefix(strings.TrimPrefix(entry, "!"), "minecraft:") {
			case "max_stack_size":
				it.Limits.MaxStackSize = -1
			case "max_damage":
				it.Limits.MaxDamage = -1
			case "damage":
				it.Limits.DamageRemoved = true
			case "unbreakable": // No item has unbreakable by default.
			case "repair_cost":
				it.RepairCostRemoved = true
			case "custom_name":
				it.Name, it.NameComp = "", false
			case "custom_data":
				it.CustomData = ""
			case "enchantments":
				it.Ench = ""
			case "stored_enchantments":
				it.StoredEnch = ""
			case "bees":
				it.Bees, it.BeeData, it.BeesRemoved, it.beeWire = 0, "", true, ""
			case "block_entity_data":
				it.BlockEntityData = itemBlockEntityData{}
			case "bucket_entity_data":
				it.BucketEntity = ""
			case "salmon/size":
				it.SalmonSize = ""
			case "axolotl/variant":
				it.AxolotlVariant = ""
			case "tropical_fish/pattern":
				it.TropicalPattern = ""
			case "tropical_fish/base_color":
				it.TropicalBaseColor = ""
			case "tropical_fish/pattern_color":
				it.TropicalPatternColor = ""
			case "block_state":
				it.BlockStateRemoved = true
			case "lock":
				it.ContainerLock = ""
			case "container_loot":
				it.LootTable, it.LootSeed = "", 0
			case "container":
				it.Contents, it.ExtraContents = nil, nil
				it.ContainerRemoved = true
			case "bundle_contents":
				it.Bundle = ""
				it.BundleSelected = 0
			case "potion_duration_scale":
				it.PotionScaleSet, it.PotionScale = false, 0
			case "potion_contents":
				it.Potion, it.PotionExtra = "", ""
			case "writable_book_content":
				it.BookWritable = ""
				it.BookWritableRemoved = true
			case "written_book_content":
				it.BookWritten = ""
			case "map_color":
				it.MapPatch.Color, it.MapPatch.ColorSet = 0, false
			case "map_decorations":
				it.MapPatch.Decorations = ""
			case "item_name":
				it.MapPatch.Translation = ""
			case "map_id":
				it.MapID = 0
			case "map_post_processing":
				it.MapPost = 0
			case "banner_patterns":
				it.BannerPatterns = ""
			case "base_color":
				it.BaseColor = 0
			case "firework_explosion":
				it.FireworkExp = ""
			case "fireworks":
				it.Fireworks = ""
			case "dye":
				it.Dye = 0
			case "dyed_color":
				it.DyedColor = 0
				it.DyedColorZero = false
			case "suspicious_stew_effects":
				it.StewEffects = ""
			case "profile":
				it.Profile = ""
			case noteBlockSoundField:
				it.NoteBlockSound = ""
			case "instrument":
				it.Instrument = ""
				it.InstrumentRemoved = true
			case "glider":
				it.Glider = gliderRemoved
			case "equippable":
				it.Equippable = equipmentRemoved
			case "weapon":
				it.Weapon = WeaponPatch{Removed: true}
			case "use_cooldown":
				it.UseCooldown = UseCooldownPatch{Removed: true}
			case "swing_animation":
				it.SwingType, it.SwingDuration, it.SwingSet, it.SwingRemoved = 0, 0, false, true
			case "ominous_bottle_amplifier":
				it.BottleAmpSet = false
				it.BottleAmp = 0
			case "pot_decorations":
				it.PotDeco = ""
				it.PotDecoRemoved = true
			default:
				return ItemStack{}, errToken("argument.item.components.unknown", tokNum), false
			}
			continue
		}
		key, val, ok := strings.Cut(entry, "=")
		if !ok {
			return ItemStack{}, errToken("argument.item.components.expected", tokNum), false
		}
		vtag := fields[key]
		if vtag == nil {
			var perr *snbtError
			vtag, _, perr = parseSNBTTag(val, 0)
			if perr != nil {
				return ItemStack{}, errToken("argument.item.components.expected", tokNum), false
			}
		}
		switch strings.TrimPrefix(key, "minecraft:") {
		case "repair_cost":
			n, ok := nbtCodecInt(snbtToValue(vtag))
			if !ok || n < 0 {
				detail := "Not a number"
				if ok {
					detail = "Value must be non-negative: " + strconv.FormatInt(int64(n), 10)
				}
				return ItemStack{}, errTokenOff("arguments.item.component.malformed", tokNum, start+len(key)+1, "minecraft:repair_cost", detail), false
			}
			it.RepairCost = n
		case "max_stack_size", "max_damage", "damage", "unbreakable":
			if detail := it.setItemLimit(component, vtag); detail != "" {
				return ItemStack{}, errTokenOff("arguments.item.component.malformed", tokNum, start+len(key)+1, "minecraft:"+component, detail), false
			}
		case "custom_name":
			value := snbtToValue(vtag)
			if failure := componentInvalid(value); failure != nil {
				message := failure.message
				if message == "" {
					message = "List must have contents"
				}
				if failure.codec {
					message = "Failed to parse either. First: Failed to parse either. First: Not a string; Second: Not a list: " + snbtCanon(vtag) + "; Second: No matching codec found"
				}
				if failure.missedInput != nil {
					raw := componentSNBT(failure.missedInput)
					if tag, end, err := parseSNBTTag(raw, 0); err == nil && end == len(raw) {
						raw = snbtCanon(tag)
					}
					message += " missed input: " + raw
				}
				return ItemStack{}, errTokenOff("arguments.item.component.malformed", tokNum, start+len(key)+1, "minecraft:custom_name", message), false
			}
			if !setItemCustomName(&it, value) {
				return ItemStack{}, errToken("argument.item.components.expected", tokNum), false
			}
		case "custom_data":
			compound, problem := itemCustomDataValue(vtag, false)
			if problem != "" {
				return ItemStack{}, errTokenOff("arguments.item.component.malformed", tokNum, start+len(key)+1, itemCustomDataComponent, problem), false
			}
			data, err := newItemCustomData(compound)
			if err != nil {
				return ItemStack{}, errTokenOff("arguments.item.component.malformed", tokNum, start+len(key)+1, itemCustomDataComponent, err.Error()), false
			}
			it.CustomData = data
		case "block_entity_data":
			data, problem := parseItemBlockEntityData(vtag)
			if problem != "" {
				return ItemStack{}, errTokenOff("arguments.item.component.malformed", tokNum, start+len(key)+1, blockEntityComponent, problem), false
			}
			it.BlockEntityData = data
		case "bucket_entity_data":
			if vtag.kind != snbtCompound {
				return ItemStack{}, errToken("argument.item.components.expected", tokNum), false
			}
			it.BucketEntity = bucketEntityDataFromNBT(snbtToValue(vtag))
		case "salmon/size":
			if vtag.kind != snbtString || (vtag.str != "small" && vtag.str != "medium" && vtag.str != "large") {
				return ItemStack{}, errToken("argument.item.components.expected", tokNum), false
			}
			it.SalmonSize = vtag.str
		case "axolotl/variant":
			if _, valid := axolotlVariantID(vtag.str); vtag.kind != snbtString || !valid {
				return ItemStack{}, errToken("argument.item.components.expected", tokNum), false
			}
			it.AxolotlVariant = vtag.str
		case "tropical_fish/pattern":
			if _, valid := tropicalPatternID(vtag.str); vtag.kind != snbtString || !valid {
				return ItemStack{}, errToken("argument.item.components.expected", tokNum), false
			}
			it.TropicalPattern = vtag.str
		case "tropical_fish/base_color", "tropical_fish/pattern_color":
			if _, valid := tropicalColorID(vtag.str); vtag.kind != snbtString || !valid {
				return ItemStack{}, errToken("argument.item.components.expected", tokNum), false
			}
			if strings.TrimPrefix(key, "minecraft:") == "tropical_fish/base_color" {
				it.TropicalBaseColor = vtag.str
			} else {
				it.TropicalPatternColor = vtag.str
			}
		case "enchantments", "stored_enchantments":
			levels, valid := itemEnchantmentMap(vtag)
			if !valid {
				return ItemStack{}, errToken("argument.item.components.expected", tokNum), false
			}
			if strings.TrimPrefix(key, "minecraft:") == "stored_enchantments" {
				it.StoredEnch = levels
			} else {
				it.Ench = levels
			}
		case "map_color":
			color, ok := nbtCodecInt(snbtToValue(vtag))
			if !ok {
				return ItemStack{}, errToken("argument.item.components.expected", tokNum), false
			}
			it.MapPatch.Color, it.MapPatch.ColorSet = color, true
		case "map_decorations":
			data, ok := mapDecorations(snbtToValue(vtag))
			if !ok {
				return ItemStack{}, errToken("argument.item.components.expected", tokNum), false
			}
			it.MapPatch.Decorations = data
		case "item_name":
			name, ok := mapTranslation(snbtToValue(vtag))
			if !ok {
				return ItemStack{}, errToken("argument.item.components.expected", tokNum), false
			}
			it.MapPatch.Translation = name
		case "map_id":
			// MapId is a bare int: filled_map[map_id=3].
			if vtag.kind != snbtNumber {
				return ItemStack{}, errToken("argument.item.components.expected", tokNum), false
			}
			n, cerr := strconv.Atoi(strings.TrimRight(vtag.num, "bBsSiIlLfFdD"))
			if cerr != nil || n < 0 {
				return ItemStack{}, errToken("argument.item.components.expected", tokNum), false
			}
			it.MapID = int32(n) + 1
		case "map_post_processing":
			// The enum names itself: lock or scale.
			if vtag.kind != snbtString {
				return ItemStack{}, errToken("argument.item.components.expected", tokNum), false
			}
			switch strings.TrimPrefix(vtag.str, "minecraft:") {
			case "lock":
				it.MapPost = mapPostLock
			case "scale":
				it.MapPost = mapPostScale
			default:
				return ItemStack{}, errToken("argument.item.components.expected", tokNum), false
			}
		case "banner_patterns":
			// BannerPatternLayers: a list of {pattern, color}
			// compounds, canonical "pattern:color,..." in order.
			if vtag.kind != snbtList {
				return ItemStack{}, errToken("argument.item.components.expected", tokNum), false
			}
			parts := make([]string, 0, len(vtag.items))
			for _, e := range vtag.items {
				if e.kind != snbtCompound {
					return ItemStack{}, errToken("argument.item.components.expected", tokNum), false
				}
				pv, ok1 := e.vals["pattern"]
				cv, ok2 := e.vals["color"]
				if !ok1 || pv.kind != snbtString || !ok2 || cv.kind != snbtString {
					return ItemStack{}, errToken("argument.item.components.expected", tokNum), false
				}
				parts = append(parts,
					strings.TrimPrefix(pv.str, "minecraft:")+":"+strings.TrimPrefix(cv.str, "minecraft:"))
			}
			it.BannerPatterns = strings.Join(parts, ",")
		case "base_color":
			// A DyeColor name — shields carry the ordinal +1.
			if vtag.kind != snbtString {
				return ItemStack{}, errToken("argument.item.components.expected", tokNum), false
			}
			ord := int32(-1)
			for i, d := range loomDyeNames {
				if strings.TrimPrefix(vtag.str, "minecraft:") == d {
					ord = int32(i)
					break
				}
			}
			if ord < 0 {
				return ItemStack{}, errToken("argument.item.components.expected", tokNum), false
			}
			it.BaseColor = ord + 1
		case "dye":
			// A DyeColor name — stored ordinal +1 like base_color.
			if vtag.kind != snbtString {
				return ItemStack{}, errToken("argument.item.components.expected", tokNum), false
			}
			ord := int32(-1)
			for i, d := range loomDyeNames {
				if strings.TrimPrefix(vtag.str, "minecraft:") == d {
					ord = int32(i)
					break
				}
			}
			if ord < 0 {
				return ItemStack{}, errToken("argument.item.components.expected", tokNum), false
			}
			it.Dye = ord + 1
		case "dyed_color":
			// DyedItemColor is one rgb int.
			if vtag.kind != snbtNumber {
				return ItemStack{}, errToken("argument.item.components.expected", tokNum), false
			}
			n, cerr := strconv.Atoi(strings.TrimRight(vtag.num, "bBsSiIlLfFdD"))
			if cerr != nil {
				return ItemStack{}, errToken("argument.item.components.expected", tokNum), false
			}
			it.DyedColor = int32(n)
			it.DyedColorZero = n == 0
		case "firework_explosion":
			exp, ok2 := parseFireworkExplosionSNBT(vtag)
			if !ok2 {
				return ItemStack{}, errToken("argument.item.components.expected", tokNum), false
			}
			it.FireworkExp = exp
		case "fireworks":
			// {flight_duration:int, explosions:[<explosion>,...]} —
			// explosions may be a list of compounds, or the
			// "explosions" entry may carry the wrapper
			// {explosions:[...]} shape; both parse the same here.
			if vtag.kind != snbtCompound {
				return ItemStack{}, errToken("argument.item.components.expected", tokNum), false
			}
			fl := 0
			if fv, present := vtag.vals["flight_duration"]; present {
				if fv.kind != snbtNumber {
					return ItemStack{}, errToken("argument.item.components.expected", tokNum), false
				}
				var err error
				fl, err = strconv.Atoi(strings.TrimRight(fv.num, "bBsSiIlLfFdD"))
				if err != nil {
					return ItemStack{}, errToken("argument.item.components.expected", tokNum), false
				}
			}
			var explosions []*snbtTag
			if ev, present := vtag.vals["explosions"]; present {
				if ev.kind != snbtList {
					return ItemStack{}, errToken("argument.item.components.expected", tokNum), false
				}
				explosions = ev.items
			}
			var b strings.Builder
			b.WriteString(strconv.Itoa(fl))
			for _, e := range explosions {
				exp, ok2 := parseFireworkExplosionSNBT(e)
				if !ok2 {
					return ItemStack{}, errToken("argument.item.components.expected", tokNum), false
				}
				b.WriteString(";" + exp)
			}
			it.Fireworks = b.String()
		case "bees":
			if problem := parseBeeRecords(&it, vtag); problem != "" {
				return ItemStack{}, errTokenOff("arguments.item.component.malformed", tokNum, start+len(key)+1, beesComponent, problem), false
			}
		case "block_state":
			if tokNum > 0 {
				if empty := vtag.vals[""]; empty != nil {
					failure := emptyPropertyKey(val, empty)
					return ItemStack{}, errTokenOff(failure.key, tokNum, start+len(key)+1+failure.pos, failure.with...), false
				}
			}
			if problem := it.parseBlockState(vtag); problem != "" {
				return ItemStack{}, errTokenOff("arguments.item.component.malformed", tokNum, start+len(key)+1, blockStateComponent, problem), false
			}
		case "bundle_contents":
			var err error
			it.Bundle, err = bundleContentsFromNBT(snbtToValue(vtag))
			if err != nil {
				return ItemStack{}, errToken("argument.item.components.expected", tokNum), false
			}
		case "container":
			malformed := func(detail string) (ItemStack, reply, bool) {
				return ItemStack{}, errTokenOff("arguments.item.component.malformed", tokNum, start+len(key)+1, "minecraft:container", detail), false
			}
			if vtag.kind != snbtList {
				return malformed("Not a list: " + snbtCompact(snbtToValue(vtag)))
			}
			it.Contents, it.ExtraContents = new([shulkerSlots]ItemStack), nil
			for _, entry := range vtag.items {
				if entry.kind != snbtCompound || entry.vals["slot"] == nil || entry.vals["item"] == nil {
					return ItemStack{}, errToken("argument.item.components.expected", tokNum), false
				}
				slot, ok := nbtCodecInt(snbtToValue(entry.vals["slot"]))
				if !ok {
					return malformed("Not a number")
				}
				if slot < 0 || slot >= itemContainerSize {
					return malformed("Value " + strconv.Itoa(int(slot)) + " outside of range [0:255]")
				}
				child, problem := parseContainerItem(s, entry.vals["item"])
				if problem != "" {
					return malformed(problem)
				}
				if limit := child.stackLimit(); child.Count > limit {
					detail := "Item stack with count of " + strconv.Itoa(int(child.Count)) + " was larger than maximum: " + strconv.Itoa(int(limit))
					return ItemStack{}, componentReply(commandError("arguments.item.malformed", detail)), false
				}
				it.putContained(int(slot), child)
			}
		case "lock", "container_loot":
			var problem string
			if component == "lock" {
				if s == nil {
					s = new(Server)
				}
				it.ContainerLock, problem = s.commandContainerLock(vtag)
			} else {
				it.LootTable, it.LootSeed, problem = commandContainerLoot(vtag)
			}
			if problem != "" {
				return ItemStack{}, errTokenOff("arguments.item.component.malformed", tokNum, start+len(key)+1, "minecraft:"+component, problem), false
			}
		case "ominous_bottle_amplifier":
			// A bare int 0-4 (the codec bounds it — out of range is a
			// malformed-component error).
			if vtag.kind != snbtNumber {
				return ItemStack{}, errToken("argument.item.components.expected", tokNum), false
			}
			n, err := strconv.ParseInt(strings.TrimRight(vtag.num, "bBsSiIlLfFdD"), 10, 64)
			if err != nil || n < 0 || n > 4 {
				return ItemStack{}, errToken("argument.item.components.expected", tokNum), false
			}
			it.BottleAmpSet = true
			it.BottleAmp = int32(n)
		case "potion_duration_scale":
			if !setPotionScale(&it, snbtToValue(vtag)) {
				return ItemStack{}, errToken("argument.item.components.expected", tokNum), false
			}
		case "potion_contents":
			if err := setPotionContents(&it, snbtToValue(vtag)); err != nil {
				return ItemStack{}, errToken("argument.item.components.expected", tokNum), false
			}
		case "profile":
			fields, ok := itemProfileFields(snbtToValue(vtag))
			if !ok {
				return ItemStack{}, errTokenOff("arguments.item.component.malformed", tokNum, start+len(key)+1, itemProfileComponent, itemProfileProblem(vtag)), false
			}
			data, err := newItemCustomData(fields)
			if err != nil {
				return ItemStack{}, errTokenOff("arguments.item.component.malformed", tokNum, start+len(key)+1, itemProfileComponent, err.Error()), false
			}
			it.Profile = data
		case noteBlockSoundField:
			if detail := componentIdentifierFailure(snbtToValue(vtag)); detail != "" {
				return ItemStack{}, errTokenOff("arguments.item.component.malformed", tokNum, start+len(key)+1, noteBlockSoundComponent, detail), false
			}
			it.NoteBlockSound = componentResourceID(vtag.str)
		case "instrument":
			// Bare instrument name — the component wraps a Holder.
			if vtag.kind != snbtString {
				return ItemStack{}, errToken("argument.item.components.expected", tokNum), false
			}
			it.Instrument = strings.TrimPrefix(vtag.str, "minecraft:")
			it.InstrumentRemoved = false
		case "glider":
			if vtag.kind != snbtCompound {
				return ItemStack{}, errTokenOff("arguments.item.component.malformed", tokNum, start+len(key)+1, "minecraft:glider", "Not a map: "+snbtCompact(snbtToValue(vtag))), false
			}
			it.Glider = gliderAdded
		case "equippable":
			if message := it.setEquippable(snbtToValue(vtag)); message != "" {
				return ItemStack{}, errTokenOff("arguments.item.component.malformed", tokNum, start+len(key)+1, "minecraft:equippable", message), false
			}
		case "weapon":
			if message := it.setWeapon(vtag); message != "" {
				return ItemStack{}, errTokenOff("arguments.item.component.malformed", tokNum, start+len(key)+1, "minecraft:weapon", message), false
			}
		case "use_cooldown":
			if message := it.setUseCooldown(vtag); message != "" {
				return ItemStack{}, errTokenOff("arguments.item.component.malformed", tokNum, start+len(key)+1, "minecraft:use_cooldown", message), false
			}
		case "swing_animation":
			if !it.setSwingAnimation(snbtToValue(vtag)) {
				return ItemStack{}, errToken("argument.item.components.expected", tokNum), false
			}
		case "suspicious_stew_effects":
			// [{id:"effect",duration:N},...] — a list of compounds,
			// joined "name:dur,...".
			if vtag.kind != snbtList {
				return ItemStack{}, errToken("argument.item.components.expected", tokNum), false
			}
			var parts []string
			bad := false
			for _, e := range vtag.items {
				if e.kind != snbtCompound {
					bad = true
					break
				}
				idv, ok1 := e.vals["id"]
				if !ok1 || idv.kind != snbtString {
					bad = true
					break
				}
				// Entry.CODEC has duration as optionalFieldOf with
				// SuspiciousStewEffects.DEFAULT_DURATION (160).
				dur := int64(160)
				if dv, ok2 := e.vals["duration"]; ok2 {
					if dv.kind != snbtNumber {
						bad = true
						break
					}
					var err error
					dur, err = strconv.ParseInt(strings.TrimRight(dv.num, "bBsSiIlLfFdD"), 10, 64)
					if err != nil {
						bad = true
						break
					}
				}
				parts = append(parts, strings.TrimPrefix(idv.str, "minecraft:")+":"+strconv.FormatInt(dur, 10))
			}
			if bad {
				return ItemStack{}, errToken("arguments.item.component.malformed", tokNum,
					"minecraft:suspicious_stew_effects", val), false
			}
			it.StewEffects = strings.Join(parts, ",")
		case "pot_decorations":
			sides, problem := parsePotSides(vtag)
			if problem != "" {
				return ItemStack{}, errTokenOff("arguments.item.component.malformed", tokNum, start+len(key)+1, potComponent, problem), false
			}
			it.PotDeco = sides
		case "writable_book_content", "written_book_content":
			// A malformed record fails the way vanilla's codec error
			// does: Malformed '<component>' component: '<value>'.
			written := strings.TrimPrefix(key, "minecraft:") == "written_book_content"
			bad := vtag.kind != snbtCompound
			content := ""
			if !bad {
				var ok bool
				content, ok = bookContentFromTag(written, vtag)
				bad = !ok
			}
			if bad {
				return ItemStack{}, errToken("arguments.item.component.malformed", tokNum,
					"minecraft:"+strings.TrimPrefix(key, "minecraft:"), val), false
			}
			if written {
				it.BookWritten = content
			} else {
				it.BookWritable = content
			}
		default:
			return ItemStack{}, errToken("argument.item.components.unknown", tokNum), false
		}
	}
	it.rememberComponentKeys(entries)
	return it, reply{}, true
}

// splitComponents splits a bracket list on top-level commas, so values
// holding commas inside {} or [] stay whole.
func splitComponents(s string) []string {
	var out []string
	var quote byte
	depth := 0
	start := 0
	for i := 0; i < len(s); i++ {
		if quote != 0 {
			switch s[i] {
			case '\\':
				i++
			case quote:
				quote = 0
			}
			continue
		}
		switch s[i] {
		case '"', '\'':
			quote = s[i]
		case '{', '[':
			depth++
		case '}', ']':
			depth--
		case ',':
			if depth == 0 {
				out = append(out, s[start:i])
				start = i + 1
			}
		}
	}
	return append(out, s[start:])
}

// readItemSource reads the stack a from-variant copies.
func (s *Server) readItemSource(d *dimension, src itemSource) (ItemStack, reply, bool) {
	if src.block {
		pos := world.Pos{X: src.x, Y: src.y, Z: src.z}
		st, r, ok := s.readItemBlock(d, pos, src.slot)
		if !ok {
			r.comp = sourceError(r.comp)
			return ItemStack{}, r, false
		}
		return st, reply{}, true
	}
	st, ok := s.itemRead(src.target, src.slot)
	if !ok {
		return ItemStack{}, componentReply(commandError("commands.item.source.no_such_slot", src.slot)), false
	}
	return st, reply{}, true
}

// sourceError rewrites a block-target error into its source form: the
// real server reports which end of the copy failed.
func sourceError(c component) component {
	if len(c.extra) == 0 {
		return c
	}
	key := c.extra[0].translate
	switch key {
	case "commands.item.target.not_a_container":
		c.extra[0].translate = "commands.item.source.not_a_container"
	case "commands.item.target.no_such_slot":
		c.extra[0].translate = "commands.item.source.no_such_slot"
	}
	return c
}

// readItemBlock reads one slot of the container at pos.
func (s *Server) readItemBlock(d *dimension, pos world.Pos, id int32) (ItemStack, reply, bool) {
	blk := d.w.GetBlock(pos)
	switch {
	case isChestBlock(blk):
		if id >= chestSlots {
			return ItemStack{}, componentReply(commandError("commands.item.target.no_such_slot", id)), false
		}
		c := s.chestAt(d, pos)
		d.chests.mu.Lock()
		s.unpackBlockContainerLoot(d, pos, c.slots[:], &c.lootTable, &c.lootSeed, nil)
		st := c.slots[id]
		d.chests.mu.Unlock()
		return st, reply{}, true
	case isFurnaceBlock(blk):
		if id >= furnaceSlots {
			return ItemStack{}, componentReply(commandError("commands.item.target.no_such_slot", id)), false
		}
		f := s.furnaceAt(d, pos)
		d.furnaces.mu.Lock()
		st := f.slots[id]
		d.furnaces.mu.Unlock()
		return st, reply{}, true
	case isHopperBlock(blk):
		if id >= hopperSlots {
			return ItemStack{}, componentReply(commandError("commands.item.target.no_such_slot", id)), false
		}
		h := s.hopperAt(d, pos)
		d.hoppers.mu.Lock()
		s.unpackHopperLoot(d, pos, h, nil)
		st := h.slots[id]
		d.hoppers.mu.Unlock()
		return st, reply{}, true
	}
	if spec, ok := containerSpecFor(blk); ok {
		if id >= int32(spec.slots) {
			return ItemStack{}, componentReply(commandError("commands.item.target.no_such_slot", id)), false
		}
		c := s.containerAt(d, pos)
		d.containers.mu.Lock()
		s.unpackBlockContainerLoot(d, pos, c.slots, &c.lootTable, &c.lootSeed, nil)
		st := c.slots[id]
		d.containers.mu.Unlock()
		return st, reply{}, true
	}
	x, y, z := int32(pos.X), int32(pos.Y), int32(pos.Z)
	return ItemStack{}, componentReply(commandError("commands.item.target.not_a_container", x, y, z)), false
}

// writeItemBlock writes one slot of the container at pos and answers
// with the block success. A write has no slot filter - the filters
// belong to the menu, which this command does not open - and writing
// the furnace's input recomputes its cook total, which is what makes
// that field follow the slot.
func (s *Server) writeItemBlock(d *dimension, pos world.Pos, id int32, st ItemStack) reply {
	blk := d.w.GetBlock(pos)
	x, y, z := int32(pos.X), int32(pos.Y), int32(pos.Z)
	size := -1
	switch {
	case isChestBlock(blk):
		size = chestSlots
	case isFurnaceBlock(blk):
		size = furnaceSlots
	case isHopperBlock(blk):
		size = hopperSlots
	default:
		if spec, ok := containerSpecFor(blk); ok {
			size = spec.slots
		}
	}
	if size < 0 {
		return componentReply(commandError("commands.item.target.not_a_container", x, y, z))
	}
	if id >= int32(size) {
		return componentReply(commandError("commands.item.target.no_such_slot", id))
	}
	// The payload is validated before the target is touched, so the cap
	// check lives in the item parse; this stays as a safety net for
	// stacks that never went through one.
	if !st.Empty() && st.Count > st.stackLimit() {
		return componentReply(overstackedItem(st))
	}
	var old ItemStack
	oldCookTotal := int32(0)
	switch {
	case isChestBlock(blk):
		c := s.chestAt(d, pos)
		d.chests.mu.Lock()
		s.unpackBlockContainerLoot(d, pos, c.slots[:], &c.lootTable, &c.lootSeed, nil)
		old = c.slots[id]
		c.slots[id] = st
		d.chests.mu.Unlock()
	case isFurnaceBlock(blk):
		f := s.furnaceAt(d, pos)
		d.furnaces.mu.Lock()
		old = f.slots[id]
		oldCookTotal = f.cookTotal
		f.slots[id] = st
		if id == furnaceInput {
			f.refreshCookTotal()
		}
		d.furnaces.mu.Unlock()
	case isHopperBlock(blk):
		h := s.hopperAt(d, pos)
		d.hoppers.mu.Lock()
		s.unpackHopperLoot(d, pos, h, nil)
		old = h.slots[id]
		h.slots[id] = st
		d.hoppers.mu.Unlock()
	default:
		c := s.containerAt(d, pos)
		d.containers.mu.Lock()
		s.unpackBlockContainerLoot(d, pos, c.slots, &c.lootTable, &c.lootSeed, nil)
		old = c.slots[id]
		c.slots[id] = st
		d.containers.mu.Unlock()
	}
	s.queueMenuCommandSlot(d, pos, int(id), old, oldCookTotal)
	// BlockEntity.setChanged on the slot write wakes comparators
	// reading this block's analog level.
	s.rsContainerChanged(d, pos)
	return opsEchoReply(translatable("commands.item.block.set.success",
		nestedCompound{key: "", value: x},
		nestedCompound{key: "", value: y},
		nestedCompound{key: "", value: z},
		itemBrackets(st)))
}

// overstackedItem is the refusal a stack larger than the item takes
// gets, naming the cap.
func overstackedItem(st ItemStack) component {
	name := mustItemName(st.ID)
	return commandError("arguments.item.overstacked",
		nestedCompound{key: "", value: "minecraft:" + name},
		nestedCompound{key: "", value: st.stackLimit()})
}

// mobItemSlot reports whether the slot exists on a LivingEntity: the
// command surface maps every EquipmentSlot (the two hands, the four
// armor pieces, and body) plus the saddle slot onto a mob, while the
// container/crafting/cursor families stay player-only.
func mobItemSlot(id int32) bool {
	switch id {
	case itemSlotMainhand, itemSlotOffhand, itemSlotFeet, itemSlotLegs,
		itemSlotChest, itemSlotHead, itemSlotBody, itemSlotSaddle:
		return true
	}
	return false
}

// mobEquipIndex maps an /item slot id onto the equipment table index
// the wire and NBT share (0 mainhand, 1 offhand, 2-5 feet..head).
func mobEquipIndex(id int32) int32 {
	switch id {
	case itemSlotMainhand:
		return equipMainHand
	case itemSlotOffhand:
		return equipOffHand
	case itemSlotFeet:
		return equipBoots
	case itemSlotLegs:
		return equipLegs
	case itemSlotChest:
		return equipChest
	case itemSlotHead:
		return equipHelmet
	}
	return -1
}

// readMobSlot reads one equipment slot off a world entity.
func readMobSlot(e *Entity, id int32) ItemStack {
	if i := mobEquipIndex(id); i >= 0 {
		return e.Equips[i]
	}
	switch id {
	case itemSlotBody:
		return e.BodyItem
	case itemSlotSaddle:
		return e.SaddleItem
	}
	return ItemStack{}
}

// writeMobSlot writes one equipment slot on a world entity and marks it
// for the next equipment update broadcast. ItemCommands applies no
// item filter on mob slots - the real server takes wolf_armor onto a
// zombie the same as onto a wolf.
func (s *Server) writeMobSlot(e *Entity, id int32, st ItemStack) {
	switch id {
	case itemSlotBody:
		e.setMobEquipment(6, st)
	case itemSlotSaddle:
		e.setMobEquipment(7, st)
	default:
		if i := mobEquipIndex(id); i >= 0 {
			e.setMobEquipment(byte(i), st)
		}
	}
}

// itemRead reads one slot off an entity target, reporting whether the
// slot exists there at all.
func (s *Server) itemRead(d *dataEntity, id int32) (ItemStack, bool) {
	if d.sess != nil {
		return readEntitySlot(d.sess, id)
	}
	if stack, ok := s.readVehicleCargoSlot(d.mob, id); ok {
		return stack, true
	}
	if d.mob != nil && mobLiving(d.mob) && mobItemSlot(id) {
		return readMobSlot(d.mob, id), true
	}
	return ItemStack{}, false
}

// itemAccepts reports whether a `with`/`from` write lands on the
// target: the slot has to exist, and on players the armor filter has
// to take the item.
func (s *Server) itemAccepts(d *dataEntity, id int32, st ItemStack) bool {
	if d.sess != nil {
		if !playerSlotValid(id) {
			return false
		}
		if !st.Empty() && !playerEquipmentAccepts(id, st) {
			return false
		}
		return true
	}
	if _, ok := s.vehicleCargoSlot(d.mob, id); ok {
		return true
	}
	return d.mob != nil && mobLiving(d.mob) && mobItemSlot(id)
}

// mobLiving is the equipment-slot precondition on a world entity:
// container vehicles expose storage independently; living entities expose
// equipment. Here the health table identifies those living types.
func mobLiving(e *Entity) bool {
	name, _ := EntityTypeName(e.Type)
	_, ok := mobHealth[name]
	return ok
}

// itemWrite applies a slot write itemAccepts already vetted.
func (s *Server) itemWrite(d *dataEntity, id int32, st ItemStack) {
	if d.sess != nil {
		s.writeEntitySlot(d.sess, id, st)
		return
	}
	if s.writeVehicleCargoSlot(d.mob, id, st) {
		return
	}
	s.writeMobSlot(d.mob, id, st)
}

// writeItemTargets applies a replace ... with/from write across every
// entity the selector produced and shapes the reply on how many
// accepted it: zero fails no_changed naming the item, one names itself,
// more report a count.
func (s *Server) writeItemTargets(targets []*dataEntity, id int32, st ItemStack) reply {
	var single *dataEntity
	applied := 0
	for _, d := range targets {
		if !s.itemAccepts(d, id, st) {
			continue
		}
		s.itemWrite(d, id, st)
		applied++
		single = d
	}
	var rep reply
	switch {
	case applied == 0:
		rep = componentReply(noChangedItem(st, id))
	case applied == 1:
		rep = opsEchoReply(translatable("commands.item.entity.set.success.single",
			single.nameComp(), itemBrackets(st)))
	default:
		rep = opsEchoReply(translatable("commands.item.entity.set.success.multiple",
			int32(applied), itemBrackets(st)))
	}
	rep.result, rep.hasResult = applied, true
	return rep
}
