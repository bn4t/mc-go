package server

import (
	"bytes"
	"sort"
	"strings"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/world"
)

// World-level state that several serverbound handlers share: the
// permission table, the game-rule defaults, block-entity NBT for the
// tag-query responses, and the command-completion engine.

// defaultGameRules is the vanilla 26.2 game-rule table with its default
// values, captured verbatim from the real server (see
// TestCaptureVanillaGameRules). TestGameRulesMatchVanilla pins the
// whole table over the wire, so a default can never drift silently.
func defaultGameRules() map[string]string {
	// Captured verbatim from the real server's Game Rule Values reply
	// (TestCaptureVanillaGameRules); TestGameRulesMatchVanilla keeps it
	// pinned.
	return map[string]string{
		"minecraft:advance_time":                         "true",
		"minecraft:advance_weather":                      "true",
		"minecraft:allow_entering_nether_using_portals":  "true",
		"minecraft:block_drops":                          "true",
		"minecraft:block_explosion_drop_decay":           "true",
		"minecraft:command_block_output":                 "true",
		"minecraft:command_blocks_work":                  "true",
		"minecraft:drowning_damage":                      "true",
		"minecraft:elytra_movement_check":                "true",
		"minecraft:ender_pearls_vanish_on_death":         "true",
		"minecraft:entity_drops":                         "true",
		"minecraft:fall_damage":                          "true",
		"minecraft:fire_damage":                          "true",
		"minecraft:fire_spread_radius_around_player":     "128",
		"minecraft:forgive_dead_players":                 "true",
		"minecraft:freeze_damage":                        "true",
		"minecraft:global_sound_events":                  "true",
		"minecraft:immediate_respawn":                    "false",
		"minecraft:keep_inventory":                       "false",
		"minecraft:lava_source_conversion":               "false",
		"minecraft:limited_crafting":                     "false",
		"minecraft:locator_bar":                          "true",
		"minecraft:log_admin_commands":                   "true",
		"minecraft:max_block_modifications":              "32768",
		"minecraft:max_command_forks":                    "65536",
		"minecraft:max_command_sequence_length":          "65536",
		"minecraft:max_entity_cramming":                  "24",
		"minecraft:max_snow_accumulation_height":         "1",
		"minecraft:mob_drops":                            "true",
		"minecraft:mob_explosion_drop_decay":             "true",
		"minecraft:mob_griefing":                         "true",
		"minecraft:natural_health_regeneration":          "true",
		"minecraft:player_movement_check":                "true",
		"minecraft:players_nether_portal_creative_delay": "0",
		"minecraft:players_nether_portal_default_delay":  "80",
		"minecraft:players_sleeping_percentage":          "100",
		"minecraft:projectiles_can_break_blocks":         "true",
		"minecraft:pvp":                                  "true",
		"minecraft:raids":                                "true",
		"minecraft:random_tick_speed":                    "3",
		"minecraft:reduced_debug_info":                   "false",
		"minecraft:respawn_radius":                       "10",
		"minecraft:send_command_feedback":                "true",
		"minecraft:show_advancement_messages":            "true",
		"minecraft:show_death_messages":                  "true",
		"minecraft:spawn_mobs":                           "true",
		"minecraft:spawn_monsters":                       "true",
		"minecraft:spawn_patrols":                        "true",
		"minecraft:spawn_phantoms":                       "true",
		"minecraft:spawn_wandering_traders":              "true",
		"minecraft:spawn_wardens":                        "true",
		"minecraft:spawner_blocks_work":                  "true",
		"minecraft:spectators_generate_chunks":           "true",
		"minecraft:spread_vines":                         "true",
		"minecraft:tnt_explodes":                         "true",
		"minecraft:tnt_explosion_drop_decay":             "false",
		"minecraft:universal_anger":                      "false",
		"minecraft:water_source_conversion":              "true",
	}
}

// blockEntityTag renders the NBT the Tag Query Response carries for the
// block entity at pos in dimension d, or nil when the block has none
// (vanilla answers with a bare TAG_End in that case). The block at pos
// decides which block entity applies, so a query for a plain block
// never conjures storage.
func (s *Server) blockEntityTag(d *dimension, pos world.Pos) []byte {
	blk := d.w.GetBlock(pos)
	if _, ok := signSpecOf(blk); ok {
		if st, ok := s.signAt(d, pos); ok {
			return signNBT(st)
		}
		return nil
	}
	name, _ := world.StateOwner(blk)
	base := strings.TrimPrefix(name, "minecraft:")
	switch base {
	case "chest", "trapped_chest", "barrel":
		if c := s.peekChest(d, pos); c != nil {
			return containerNBT(name, c.slots[:], d.beNames[pos], c.lootTable, c.lootSeed)
		}
	case "furnace", "blast_furnace", "smoker":
		if f := s.peekFurnace(d, pos); f != nil {
			return containerNBT(name, f.slots[:], d.beNames[pos], "", 0)
		}
	case "hopper":
		if h := s.peekHopper(d, pos); h != nil {
			return containerNBT(name, h.slots[:], d.beNames[pos], "", 0)
		}
	case "beacon":
		return beaconNBT(name, d, pos)
	}
	// The generic container store covers shulker boxes, dispensers,
	// brewing stands, crafters and the rest — everything that routes
	// through containerSpecFor.
	if _, ok := containerSpecFor(blk); ok {
		d.containers.mu.Lock()
		c := d.containers.containers[pos]
		d.containers.mu.Unlock()
		if c != nil {
			return containerNBT(name, c.slots, d.beNames[pos], c.lootTable, c.lootSeed)
		}
		// A container record exists only after the menu or a tag
		// touched it; a virgin container still answers its empty NBT.
		return containerNBT(name, nil, d.beNames[pos], "", 0)
	}
	return nil
}

// peekChest returns existing chest storage without creating any.
func (s *Server) peekChest(d *dimension, pos world.Pos) *chestData {
	d.chests.mu.Lock()
	defer d.chests.mu.Unlock()
	return d.chests.chests[pos]
}

// peekFurnace returns existing furnace storage without creating any.
func (s *Server) peekFurnace(d *dimension, pos world.Pos) *furnaceData {
	d.furnaces.mu.Lock()
	defer d.furnaces.mu.Unlock()
	return d.furnaces.furnaces[pos]
}

// peekHopper returns existing hopper storage without creating any.
func (s *Server) peekHopper(d *dimension, pos world.Pos) *hopperData {
	d.hoppers.mu.Lock()
	defer d.hoppers.mu.Unlock()
	return d.hoppers.hoppers[pos]
}

// containerNBT builds a container block entity's NBT: the vanilla
// "Items" list of {Slot, id, count} compounds plus the identifying id,
// with the block entity's typed CustomName and
// LootTable/LootTableSeed fields when present.
func containerNBT(id string, slots []ItemStack, customName any, lootTable string, lootSeed int64) []byte {
	items := nbt.List{Elem: nbt.TagCompound}
	for i, it := range slots {
		if it.Empty() {
			continue
		}
		name, ok := itemNameOf(it.ID)
		if !ok {
			continue
		}
		items.Items = append(items.Items, map[string]any{
			"Slot":  int8(i),
			"id":    name,
			"count": int32(it.Count),
		})
	}
	m := map[string]any{
		"id": id,
	}
	// trySaveLootTable: an armed table replaces Items in the saved tag.
	if lootTable != "" {
		m["LootTable"] = lootTable
		if lootSeed != 0 {
			m["LootTableSeed"] = lootSeed
		}
	} else {
		m["Items"] = items
	}
	if customName != nil {
		m["CustomName"] = customName
	}
	var buf bytes.Buffer
	_ = nbt.WriteUnnamed(&buf, m)
	return buf.Bytes()
}

// beaconNBT renders a beacon block entity's tag the way the real
// server saves it: Levels plus the chosen effect ids. The payment slot
// lives on the menu container, so the block entity never carries Items.
func beaconNBT(id string, d *dimension, pos world.Pos) []byte {
	m := map[string]any{"id": id}
	levels := int32(0)
	if be := d.beacons[pos]; be != nil {
		levels = int32(be.levels)
		if be.primary != "" {
			m["primary_effect"] = "minecraft:" + be.primary
		}
		if be.secondary != "" {
			m["secondary_effect"] = "minecraft:" + be.secondary
		}
	}
	m["Levels"] = levels
	if n := d.beNames[pos]; n != nil {
		m["CustomName"] = n
	}
	var buf bytes.Buffer
	_ = nbt.WriteUnnamed(&buf, m)
	return buf.Bytes()
}

// selectHotbar switches the held hotbar slot and re-syncs the client's
// selected-slot display; the equipment delta goes out on the next tick.
func (sess *Session) selectHotbar(slot int32) {
	if slot < 0 || slot > 8 {
		return
	}
	sess.held.Store(slot)
	_ = sess.server.sendSetHeldSlot(sess, slot)
}

// dispatchCommandText runs a slash command's text through the command
// registry, the shared path for Chat Command, signed Chat Command, and
// commands run from other packets. text may include or omit the leading
// slash.
func (s *Server) dispatchCommandText(sess *Session, text string) {
	body := strings.TrimPrefix(text, "/")
	fields := strings.Fields(body)
	if len(fields) == 0 {
		return
	}
	name := sess.getName()
	displayName := s.teamFormattedName(sess)
	r, ok := s.runCommand(name, fields[0], fields[1:])
	if !ok {
		r = reply{comp: unknownCommand(), styled: true, fail: &failMark{}}
	}
	s.sendCommandReplyNamed(sess, displayName, body, r)
}

func (s *Server) sendCommandReply(sess *Session, input string, r reply) {
	s.sendCommandReplyNamed(sess, s.teamFormattedName(sess), input, r)
}

func (s *Server) sendCommandReplyNamed(sess *Session, displayName component, input string, r reply) {
	if s.gameRuleBool("minecraft:send_command_feedback") {
		s.sendReplyNamed(sess, displayName, r)
		if r.fail != nil {
			s.sendSystemChatComponent(sess, errorContext(input, r.fail.cursor(input)))
		}
	}
	if r.afterFeedback != nil {
		r.afterFeedback()
	}
}

// handleInteract processes a right-click use on an entity: Interact
// (0x1A). The 26.2 record is (entityId, hand, location LpVec3,
// usingSecondaryAction) — there is no action discriminator: attacks
// arrive as their own Attack packet (0x01). The LpVec3 starts with a
// byte that is 0 for Vec3.ZERO, otherwise three packed fields over six
// bytes (plus a trailing VarInt when bit 2 of the first byte is set).
// The click height also selects an armor stand equipment slot.
func (s *Server) handleInteract(sess *Session, p protocol.Packet) {
	r := protocol.NewPacketReader(p.Data)
	id, err := r.VarInt()
	var hand int32
	if err == nil {
		hand, err = r.VarInt()
	}
	var clickY float64
	if err == nil {
		_, clickY, _, err = r.ReadLpVec3()
	}
	var sneaking bool
	if err == nil {
		sneaking, err = readPlayBool(r, sess.ver.Protocol)
	}
	if !s.checkDecodedPlayBody(sess, p, "ServerboundInteractPacket", err, r.Remaining()) {
		return
	}
	if sess.ver.Protocol == ProtocolVersion {
		if !sess.interactionsOpen(s.TickCount()) {
			return
		}
		// Even a missing or out-of-reach target updates Shift.
		sess.setShiftKey(sneaking)
		if hand < 0 || hand > 1 {
			hand = 0
		}
	}
	target, ok := s.entities.Get(id)
	if !ok || !s.withinInteractRange(sess, &target) {
		return
	}
	// An entity pick can still select a target across the border.
	if sess.ver.Protocol == ProtocolVersion && !s.borderContainsBlock(sess.dimName(), target.X, target.Z) {
		return
	}
	// Vanilla's Player.interactOn: entity.interact first — sneak
	// leash-transfer, leash-shears, equipment-shears, then the
	// unleash/lead-attach pair — each returning SUCCESS to end the
	// call; then mobInteract's handlers; the item's
	// interactLivingEntity (wool shears) runs last.
	if s.leashShiftTransfer(sess, id, sneaking) {
		return
	}
	if s.shearOffLeashConnections(sess, id, hand) {
		return
	}
	if s.shearAnimal(sess, id, hand, sneaking) {
		return
	}
	if s.leashUnleashOrAttach(sess, id, hand) {
		return
	}
	if s.creeperIgniterInteract(sess, id, hand) {
		return
	}
	if s.goldenDandelion(sess, id, hand) {
		return
	}
	if s.feedTadpole(sess, id, hand) {
		return
	}
	s.bucketFish(sess, id, hand)
	if s.milkInteract(sess, id, hand) {
		return
	}
	if s.stewInteract(sess, id, hand) {
		return
	}
	if s.mooshroomFeedInteract(sess, id, hand) {
		return
	}
	// Horse.mobInteract overrides Animal.mobInteract for the whole
	// equine family — its food/makeMad arms must run before the
	// generic Animal feed arm (and gate it off entirely for
	// equines).
	if s.equineInteract(sess, id, hand, sneaking) {
		return
	}
	if s.camelInteract(sess, id, hand, sneaking) {
		return
	}
	if s.feedAnimal(sess, id, hand) {
		return
	}
	// A tame attempt consumed the action (SUCCESS_SERVER) — the
	// post-tame owner-toggle arm never runs on that same click.
	if s.tameAnimal(sess, id, hand) {
		return
	}
	if s.tamableCollarDye(sess, id, hand) {
		return
	}
	if s.wolfArmorInteract(sess, id, hand) {
		return
	}
	s.tamableSitToggle(sess, id, hand)
	if s.equipMountChest(sess, id, hand, sneaking) {
		return
	}
	if s.vehicleCargoInteract(sess, id, sneaking) {
		return
	}
	if sneaking {
		s.sendMountMenu(sess, id, false)
	}
	s.rideVehicle(sess, id, sneaking)
	s.tradeVillager(sess, id, hand)
	// Allay.mobInteract's first arm: a dancing allay duplicates on an
	// amethyst shard while DATA_CAN_DUPLICATE holds — before the item
	// hand-off.
	if s.allayDuplicate(sess, id, hand) {
		return
	}
	s.giveAllay(sess, id, hand)
	s.cureZombieVillager(sess, id, hand)
	s.armorStandInteract(sess, id, hand, clickY)
	if s.dyeSheepInteract(sess, id, hand) {
		return
	}
	s.shearMobItemPhase(sess, id, hand, sneaking)
	s.interactEntityAdv(sess, id, hand)
}

// Picking and using an entity both require a strictly smaller distance
// than the effective interaction range plus three blocks.
func (s *Server) withinInteractRange(sess *Session, target *Entity) bool {
	if sess.ver.Protocol == ProtocolVersion {
		if target.Dim != sess.dimName() {
			return false
		}
		dims := entityBBDims(target)
		x, y, z := target.X, target.Y, target.Z
		if target.Type == mustEntityType("player") {
			if other := s.sessionByEntityID(target.ID); other != nil {
				bounds := chestBoundsOf(other)
				x, y, z = bounds.x, bounds.y, bounds.z
				dims = [2]float64{2 * bounds.half, bounds.height}
			}
		}
		return withinPlayerEntityRange(sess, x, y, z, dims[0], dims[1], 3)
	}
	name, _ := EntityTypeName(target.Type)
	width, height := entityBox(name)
	x, y, z, _, _, _ := sess.Pos()
	return entityBoxDistanceSquared(x, y+1.62, z, target.X, target.Y, target.Z, width, height) < 36
}

// handlePlayerCommand processes sprint, leave-bed, mount, and elytra
// actions after the client's terrain is ready.
func (s *Server) handlePlayerCommand(sess *Session, p protocol.Packet) {
	currentProtocol := sess.ver.Protocol == ProtocolVersion
	r := protocol.NewPacketReader(p.Data)
	_, err := r.VarInt() // entity id
	var action, data int32
	if err == nil {
		action, err = r.VarInt()
	}
	if err == nil && currentProtocol && (action < 0 || action > 6) {
		s.disconnectPlayDecodeError(sess, p.ID, "ServerboundPlayerCommandPacket", 0)
		return
	}
	if err == nil {
		data, err = r.VarInt() // jump boost
	}
	if !s.checkDecodedPlayBody(sess, p, "ServerboundPlayerCommandPacket", err, r.Remaining()) {
		return
	}
	if currentProtocol && !sess.interactionsOpen(s.TickCount()) {
		return
	}
	// Vanilla 26.2's PlayerCommand actions; sneaking left the enum for
	// the player_input packet.
	switch action {
	case 0: // stop sleeping
		s.stopSleeping(sess)
	case 1, 2: // start or stop sprinting
		sprinting := action == 1
		if currentProtocol && sess.sprinting == sprinting {
			return
		}
		sess.sprinting = sprinting
		if currentProtocol {
			sess.queueInputFlags()
		} else {
			s.broadcastSharedFlags(sess)
		}
	case 3: // start riding jump
		s.vehicleStartJump(sess, data)
	case 4: // stop riding jump — vehicle.handleStopJump is empty on
		// both AbstractHorse and Camel; nothing wire-visible runs.
	case 5: // open vehicle inventory
		s.vehicleOpenInventory(sess)
	case 6: // start flying with elytra
		// Vanilla runs tryToStartFallFlying regardless of game mode —
		// canGlide's airborne/passenger/levitation/glider checks do
		// the gating; a second packet while gliding toggles it off.
		s.tryStartFallFlying(sess)
	}
}

// commandArgSuggesters supplies argument completions per command. Each
// entry answers for the argument position (0 is the first argument
// after the command name) and may inspect the earlier arguments.
var commandArgSuggesters = map[string]func(*Server, *Session, []string) []string{
	"give": func(s *Server, sess *Session, prior []string) []string {
		if len(prior) == 0 {
			return s.onlinePlayerNames()
		}
		return itemNames()
	},
	"tp": func(s *Server, sess *Session, prior []string) []string {
		return s.onlinePlayerNames()
	},
	"teleport": func(s *Server, sess *Session, prior []string) []string {
		return s.onlinePlayerNames()
	},
	"kick": func(s *Server, sess *Session, prior []string) []string {
		return s.onlinePlayerNames()
	},
	"summon": func(s *Server, sess *Session, prior []string) []string {
		return allEntityTypeNames()
	},
	"execute": func(s *Server, sess *Session, prior []string) []string {
		if len(prior) == 0 {
			return []string{"in"}
		}
		if prior[0] == "in" && len(prior) == 1 {
			return []string{"minecraft:overworld", "minecraft:the_end", "minecraft:the_nether"}
		}
		return nil
	},
	"setblock": func(s *Server, sess *Session, prior []string) []string {
		if len(prior) < 3 {
			return nil
		}
		return blockNames()
	},
	"gamemode": func(s *Server, sess *Session, prior []string) []string {
		return []string{"survival", "creative", "adventure", "spectator"}
	},
	"difficulty": func(s *Server, sess *Session, prior []string) []string {
		return []string{"peaceful", "easy", "normal", "hard"}
	},
	"gamerule": func(s *Server, sess *Session, prior []string) []string {
		if len(prior) == 0 {
			return s.gameRuleNames()
		}
		return []string{"true", "false"}
	},
	"kill": func(s *Server, sess *Session, prior []string) []string {
		return s.onlinePlayerNames()
	},
	"effect": func(s *Server, sess *Session, prior []string) []string {
		if len(prior) == 0 {
			return s.onlinePlayerNames()
		}
		return nil
	},
}

// handleCommandSuggestion answers a tab-completion request with the
// Command Suggestions Response. Argument parsers select the replacement
// range, which may cover a whole argument or only its numeric unit suffix.
func (s *Server) handleCommandSuggestion(sess *Session, p protocol.Packet) {
	const maxSuggestionUnits = 32500
	r := protocol.NewPacketReader(p.Data)
	tx, err := r.VarInt()
	var text string
	if err == nil {
		if sess.ver.Protocol == ProtocolVersion {
			text, err = readJavaString(r, maxSuggestionUnits)
		} else {
			text, err = r.String()
		}
	}
	if !s.checkDecodedPlayBody(sess, p, "ServerboundCommandSuggestionPacket", err, r.Remaining()) {
		return
	}
	start, length, matches, tooltips := s.suggestCompletions(sess, text)

	if sess.ver.Protocol == ProtocolVersion {
		if command, arg, ok := strings.Cut(strings.TrimPrefix(text, "/"), " "); ok && arg == "@" && sess.opLevel() >= 2 {
			switch command {
			case "msg", "tp":
				start, length = len(text)-1, 1
				matches = []string{"@a", "@e", "@n", "@p", "@r", "@s"}
				tooltips = make(map[string]string, len(matches))
				for _, match := range matches {
					tooltips[match] = "argument.entity.selector." + selectorSuggestionTooltips[match]
				}
			}
		}
		if len(matches) == 0 {
			start, length = 0, 0
		} else {
			length = javaStringLength(text[start : start+length])
			start = javaStringLength(text[:start])
		}
	}
	var b protocol.Buffer
	b.VarInt(tx)
	b.VarInt(int32(start))
	b.VarInt(int32(length))
	b.VarInt(int32(len(matches)))
	for _, m := range matches {
		b.String(m)
		tooltip := tooltips[m]
		b.Bool(tooltip != "")
		if tooltip != "" {
			b.Raw(translatable(tooltip).content())
		}
	}
	_ = sess.write(sess.ids().PlayCommandSuggestionsCB, b.Bytes())
}

var selectorSuggestionTooltips = map[string]string{
	"@a": "allPlayers",
	"@e": "allEntities",
	"@n": "nearestEntity",
	"@p": "nearestPlayer",
	"@r": "randomPlayer",
	"@s": "self",
}

// suggestCompletions returns the replacement range and matching values
// at the command cursor. text is the request body, which
// includes the leading slash for commands.
func (s *Server) suggestCompletions(sess *Session, text string) (start, length int, matches []string, tooltips map[string]string) {
	body := text
	offset := 0
	if strings.HasPrefix(body, "/") {
		body = body[1:]
		offset = 1
	}
	// The word under the cursor starts after the last space.
	wordStart := strings.LastIndexByte(body, ' ') + 1
	word := body[wordStart:]
	start = offset + wordStart
	length = len(word)
	prior := strings.Fields(body[:wordStart])

	if len(prior) == 0 {
		// Completing the command name itself.
		prefix := strings.ToLower(word)
		for _, name := range s.helpNames() {
			if name != word && strings.HasPrefix(strings.ToLower(name), prefix) {
				matches = append(matches, name)
			}
		}
		if len(matches) == 0 {
			return 0, 0, nil, nil
		}
		sort.Strings(matches)
		return start, length, matches, nil
	}
	if prior[0] == "time" {
		start, length, matches = s.suggestTimeArguments(sess, prior[1:], word, start)
		return start, length, matches, nil
	}
	if matches, tooltips, handled := s.suggestAdminArguments(sess, prior, word); handled {
		if len(matches) == 0 {
			return 0, 0, nil, nil
		}
		return len(utf16Of(text[:start])), len(utf16Of(word)), matches, tooltips
	}
	if prior[0] == "tick" && sess.ver.Protocol == ProtocolVersion {
		start, length, matches = suggestTickArguments(sess, prior[1:], word, start)
		return start, length, matches, nil
	}
	if prior[0] == "trigger" && sess.ver.Protocol == ProtocolVersion {
		start, length, matches = s.suggestTriggerArguments(sess.getName(), prior[1:], word, start)
		return start, length, matches, nil
	}
	if sess.ver.Protocol == ProtocolVersion {
		switch prior[0] {
		case "tag":
			return start, length, s.suggestTagRemove(sess, splitCommandArgs(body[:wordStart])[1:], word), nil
		case "bossbar":
			return start, length, s.suggestBossbarIDs(sess, prior[1:], word), nil
		case "random":
			// Brigadier consumes exactly one argument separator.
			args := strings.Split(body[:wordStart-1], " ")
			return start, length, s.suggestRandomArguments(sess.opLevel(), args[1:], word), nil
		}
	}
	provider := commandArgSuggesters[prior[0]]
	if provider == nil {
		return start, length, nil, nil
	}
	for _, cand := range provider(s, sess, prior[1:]) {
		if strings.HasPrefix(cand, word) {
			matches = append(matches, cand)
		}
	}
	sort.Strings(matches)
	if len(matches) > 64 {
		matches = matches[:64]
	}
	return start, length, matches, nil
}

// onlinePlayerNames lists the names of players in the play stage.
func (s *Server) onlinePlayerNames() []string {
	var out []string
	s.sessions.Range(func(_, v any) bool {
		sess, ok := v.(*Session)
		if !ok || sess.state.Load() != StatePlay {
			return true
		}
		if name := sess.getName(); name != "" {
			out = append(out, name)
		}
		return true
	})
	sort.Strings(out)
	return out
}

// gameRuleNames lists the game rules with their minecraft: prefix
// stripped, which is how /gamerule names them.
func (s *Server) gameRuleNames() []string {
	s.rulesMu.RLock()
	out := make([]string, 0, len(s.gameRules))
	for name := range s.gameRules {
		out = append(out, strings.TrimPrefix(name, "minecraft:"))
	}
	s.rulesMu.RUnlock()
	sort.Strings(out)
	return out
}

// itemNames lists every item registry name with its minecraft: prefix
// stripped, the form the vanilla client completes.
func itemNames() []string {
	out := make([]string, 0, len(world.ItemIDs))
	for name := range world.ItemIDs {
		out = append(out, strings.TrimPrefix(name, "minecraft:"))
	}
	sort.Strings(out)
	return out
}

// blockNames lists every block registry name, prefix stripped.
func blockNames() []string {
	all := world.BlockNames()
	out := make([]string, 0, len(all))
	for _, name := range all {
		out = append(out, strings.TrimPrefix(name, "minecraft:"))
	}
	sort.Strings(out)
	return out
}

// allEntityTypeNames lists every entity type name, prefix stripped.
func allEntityTypeNames() []string {
	out := make([]string, 0, len(entityTypeNames))
	for _, name := range entityTypeNames {
		out = append(out, strings.TrimPrefix(name, "minecraft:"))
	}
	sort.Strings(out)
	return out
}
