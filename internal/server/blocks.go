package server

import (
	"fmt"
	"math"
	"reflect"
	"strconv"
	"strings"

	"mc-go/api/event"
	"mc-go/internal/world"
)

// BlockChange is published on TopicBlockChange for plugins. PX/PY/PZ
// snapshot the actor's feet position for reach checks.
type BlockChange = event.BlockChange

// parseBlockSpec maps a user token to a world block: a block name with
// an optional vanilla property list, e.g. "water[level=3]",
// "oak_stairs[facing=east,half=top]", or a bare "stone".
//
// props reports the properties the token pinned (nil for a bare name):
// vanilla's BlockPredicate is a subset test, so only named properties
// are compared and the rest are wildcards — "minecraft:cave_vines"
// matches any cave vine and "cave_vines[age=2]" ignores berries.
func parseBlockSpec(tok string) (blk world.Block, props map[string]string, ok bool) {
	s := strings.ToLower(strings.TrimSpace(tok))
	s = strings.TrimPrefix(s, "minecraft:")
	name := s
	if i := strings.IndexByte(s, '['); i >= 0 {
		if !strings.HasSuffix(s, "]") {
			return world.Air, nil, false
		}
		name = strings.TrimSpace(s[:i])
		body := strings.TrimSpace(s[i+1 : len(s)-1])
		props = map[string]string{}
		if body != "" {
			for _, kv := range strings.Split(body, ",") {
				k, v, ok := strings.Cut(kv, "=")
				if !ok {
					return world.Air, nil, false
				}
				props[strings.TrimSpace(k)] = strings.TrimSpace(v)
			}
		}
	}
	// "grass" is the long-standing alias for grass_block.
	if name == "grass" {
		name = "grass_block"
	}
	b, ok := world.BlockStateOf(name, props)
	if !ok {
		return world.Air, nil, false
	}
	return b, props, true
}

// parseBlockName resolves a token to a concrete state, the default state
// for a bare name.
func parseBlockName(tok string) (world.Block, bool) {
	b, _, ok := parseBlockSpec(tok)
	return b, ok
}

// parseCoord resolves one axis token to an absolute block coordinate.
// Vanilla subset: "12" absolute, "~" base, "~-3"/"~2" relative.
// base is the sender's block coordinate (floor of position).
func parseCoord(tok string, base int) (int, error) {
	if tok == "~" {
		return base, nil
	}
	if strings.HasPrefix(tok, "~") {
		off, err := strconv.Atoi(strings.TrimPrefix(tok, "~"))
		if err != nil {
			return 0, err
		}
		return base + off, nil
	}
	v, err := strconv.Atoi(tok)
	if err != nil {
		return 0, err
	}
	return v, nil
}

// commandTargetable reports whether a tracked Java connection can receive
// gameplay updates. A connection becomes eligible after its join burst.
func (sess *Session) commandTargetable() bool {
	return sess.gameplayTickReady() && !sess.gone() && sess.reconfiguration.Load() == nil
}

// findSessionByName returns a Play session for a player name.
func (s *Server) findSessionByName(name string) *Session {
	var found *Session
	s.sessions.Range(func(_, v any) bool {
		sess := v.(*Session)
		if !sess.commandTargetable() {
			return true
		}
		if sess.getName() == name {
			found = sess
			return false
		}
		return true
	})
	return found
}

// baseBlockPos returns the sender's block coordinates for "~" resolution.
func (s *Server) baseBlockPos(player string) (int, int, int) {
	if frame := s.commandFrame(player); frame != nil {
		return int(math.Floor(frame.pos[0])), int(math.Floor(frame.pos[1])), int(math.Floor(frame.pos[2]))
	}
	if sess := s.findSessionByName(player); sess != nil {
		if sess.execPos != nil {
			p := sess.execPos
			return int(math.Floor(p[0])), int(math.Floor(p[1])), int(math.Floor(p[2]))
		}
		if sess.execEnt != nil && sess.execEnt.mob != nil {
			m := sess.execEnt.mob
			return int(math.Floor(m.X)), int(math.Floor(m.Y)), int(math.Floor(m.Z))
		}
		x, y, z, _, _, _ := sess.Pos()
		return int(math.Floor(x)), int(math.Floor(y)), int(math.Floor(z))
	}
	// Fallback to world spawn when the sender has no session (tests).
	sx, sy, sz := s.WorldSpawn()
	return int(math.Floor(sx)), int(math.Floor(sy)), int(math.Floor(sz))
}

// dimOf returns the acting player's dimension, or the overworld when
// the name has no session (tests, console).
func (s *Server) dimOf(player string) *dimension {
	if frame := s.commandFrame(player); frame != nil {
		return frame.dim
	}
	if sess := s.findSessionByName(player); sess != nil {
		return sess.dimension()
	}
	return s.dims[dimOverworld]
}

type setblockInput struct {
	pos   world.Pos
	state world.Block
	tag   *snbtTag
	mode  string
}

// Parse before checking the target chunk. Execute branches with no
// executor must still report malformed positions, states and modes.
// first is the position of X. The command dispatcher supplies the whole
// input, while a direct handler call receives only the arguments.
func (s *Server) parseSetblock(source *commandSourceFrame, args []string, first int, tail commandTail) (setblockInput, *reply) {
	if len(args) == 0 {
		root := max(0, first-1)
		if bad := tail.reject(true, root, "command.unknown.argument"); bad != nil {
			return setblockInput{}, bad
		}
		return setblockInput{}, errp(errTokenEnd("command.unknown.command", root))
	}
	xyz, bad := s.parseSourceBlockPos(source, args, first)
	if bad != nil {
		return setblockInput{}, bad
	}
	if len(args) == 3 {
		if tail.extra() && tail.input[tail.end] == ' ' {
			return setblockInput{}, errp(errAbsCmd("argument.block.id.invalid", tail.end+1, "minecraft:"))
		}
		if bad := tail.reject(false, first+2, "command.unknown.argument"); bad != nil {
			return setblockInput{}, bad
		}
		return setblockInput{}, errp(errTokenEnd("command.unknown.command", first+2))
	}
	state, _, tag, bad := parseCommandBlockState(args[3], first+3)
	if bad != nil {
		return setblockInput{}, bad
	}
	mode := "replace"
	if len(args) > 4 {
		// The argument splitter skips horizontal whitespace. The mode
		// literal must start immediately after one space.
		if tail.input != "" {
			_, end := tokenBounds(tail.input, first+3)
			start, _ := nextCommandArg(tail.input, end)
			if end < len(tail.input) && (tail.input[end] != ' ' || start != end+1) {
				tail.end = end
				return setblockInput{}, tail.reject(false, first+3, "command.unknown.argument")
			}
		}
		mode = args[4]
		switch mode {
		case "keep", "destroy", "strict", "replace":
		default:
			return setblockInput{}, errp(errToken("command.unknown.argument", first+4))
		}
	}
	if len(args) > 5 {
		return setblockInput{}, errp(errToken("command.unknown.argument", first+5))
	}
	if bad := tail.reject(len(args) == 5, first+len(args)-1, "command.unknown.argument"); bad != nil {
		return setblockInput{}, bad
	}
	return setblockInput{pos: world.Pos{X: xyz[0], Y: xyz[1], Z: xyz[2]}, state: state, tag: tag, mode: mode}, nil
}

// runSetblock implements "/setblock <x> <y> <z> <block>".
// It updates the sharded world, publishes a BlockChange event, and fans
// a Block Update out to tracking sessions (vanilla behavior for single
// edits; full columns still stream via Chunk Data on join/move).
func (s *Server) runSetblock(player string, args []string) reply {
	source := s.commandSourceSnapshot(player)
	input, bad := s.parseSetblock(source, args, 0, commandTail{})
	if bad != nil {
		return *bad
	}
	pos, blk, tag, mode := input.pos, input.state, input.tag, input.mode
	d := s.dimOf(player)
	if reason := s.commandBlockPositionError(d, pos, source.remoteRcon); reason != "" {
		return componentReply(commandError(reason))
	}
	x, y, z := pos.X, pos.Y, pos.Z
	previous := d.w.GetBlock(pos)
	keepOccupied := mode == "keep" && !world.IsAir(previous)
	placeInEmptySection := mode != "destroy" && world.IsAir(blk) && world.IsAir(previous) && !d.w.SectionHasNonAir(pos)
	if keepOccupied || placeInEmptySection {
		r := componentReply(commandError("commands.setblock.failed"))
		r.result, r.hasResult = 0, true
		return r
	}
	var previousData map[string]any
	if tag != nil {
		previousData, _ = s.blockEntitySaveMap(d, pos)
	}
	if mode == "destroy" {
		s.fillDestroyCell(d, pos, previous)
	}
	beforePlace := d.w.GetBlock(pos)
	skipPlace := mode == "destroy" && world.IsAir(blk) && world.IsAir(beforePlace)
	placementChanged := beforePlace != blk
	if !skipPlace {
		if mode == "strict" {
			s.setSilentBlockWithPolicy(d, pos, blk, true, true)
		} else {
			// Command flag 256 suppresses retiring block-entity contents,
			// independently of onPlace and neighbour callbacks.
			s.structureRetireBlockEntity(d, pos, beforePlace, blk)
			s.setBlockAndBroadcastNotify(player, pos, blk, true)
		}
	}
	s.commandBlockLoadTag(d, pos, tag)
	s.emitLightUpdate(d, pos)
	if tag != nil && hasChestStorage(blk) {
		if lock := tag.vals["lock"]; lock != nil {
			s.restoreContainerLock(d, pos, snbtToValue(lock))
		}
		c := s.chestAt(d, pos)
		if lt, ok := tag.vals["LootTable"]; ok && lt.kind == snbtString {
			c.lootTable = lt.str
		}
		if sd, ok := tag.vals["LootTableSeed"]; ok && sd.kind == snbtNumber {
			if n, err := strconv.ParseInt(strings.TrimRight(sd.num, "lL"), 10, 64); err == nil {
				c.lootSeed = n
			}
		}
		if items := snbtItems(tag); items != nil {
			for slot, it := range items {
				if slot < len(c.slots) {
					c.slots[slot] = it
				}
			}
		}
	}
	machine := isFurnaceBlock(blk) || isHopperBlock(blk) || isBlockNamed(blk, "brewing_stand") || isBlockNamed(blk, "crafter") || isBlockNamed(blk, "comparator")
	if tag != nil && machine {
		// Load counters and slots together. The placed block owns its type.
		be := snbtToValue(tag).(map[string]any)
		if isHopperBlock(blk) {
			// Replacing an existing hopper resets an omitted cooldown too.
			if _, present := be["TransferCooldown"]; !present {
				be["TransferCooldown"] = int32(-1)
			}
		}
		name, _ := world.StateOwner(blk)
		be["id"] = "minecraft:" + name
		be["x"], be["y"], be["z"] = int32(x), int32(y), int32(z)
		s.restoreBlockEntity(d, be)
	}
	if name, _ := world.StateOwner(blk); (name == "structure_block" || name == "jigsaw" || name == "test_block" || name == "test_instance_block" || name == "jukebox" || name == "lectern") && tag != nil {
		be := snbtToValue(tag).(map[string]any)
		be["id"] = "minecraft:" + name
		be["x"], be["y"], be["z"] = int32(x), int32(y), int32(z)
		s.restoreBlockEntity(d, be)
	}
	beSpec, hasEntity := blockEntityOf(blk)
	ownFields := hasEntity && hasStorageFields(beSpec.name)
	if tag != nil && hasEntity && (ownFields || beSpec.name == "minecraft:copper_golem_statue" || isSignLikeBlock(blk) || isSculkSensor(bstate(blk))) {
		be := snbtToValue(tag).(map[string]any)
		be["id"], be["x"], be["y"], be["z"] = beSpec.name, int32(x), int32(y), int32(z)
		s.restoreBlockEntity(d, be)
	}
	if name, _ := world.StateOwner(blk); name == "jigsaw" {
		s.jigsawAt(d, pos)
	}
	if name, _ := world.StateOwner(blk); name == "test_block" {
		s.testBlockAt(d, pos)
	}
	if name, _ := world.StateOwner(blk); name == "test_instance_block" {
		s.testInstanceAt(d, pos)
	}
	// The lectern loaded Book and Page above. Its single menu slot
	// does not accept the inventory tag of a storage block.
	if tag != nil && !machine && !ownFields && !isBlockNamed(blk, "lectern") {
		if name, ok := tag.vals["CustomName"]; ok {
			restoreContainerName(d, pos, snbtToValue(name))
		}
		// The beacon has no inventory. Its power fields also use the
		// native load path for live edits and cold starts.
		if isBlockNamed(blk, "beacon") {
			s.restoreBeacon(d, pos, snbtToValue(tag).(map[string]any))
		} else if _, ok := containerSpecFor(blk); ok {
			if c := s.containerAt(d, pos); c != nil {
				if lock := tag.vals["lock"]; lock != nil && c.spec.acceptsLock() {
					s.restoreContainerLock(d, pos, snbtToValue(lock))
				}
				if lt, ok := tag.vals["LootTable"]; ok && lt.kind == snbtString {
					c.lootTable = lt.str
				}
				if sd, ok := tag.vals["LootTableSeed"]; ok && sd.kind == snbtNumber {
					if n, err := strconv.ParseInt(strings.TrimRight(sd.num, "lL"), 10, 64); err == nil {
						c.lootSeed = n
					}
				}
				if items := snbtItems(tag); items != nil {
					d.containers.mu.Lock()
					for slot, it := range items {
						if slot < len(c.slots) {
							c.slots[slot] = it
						}
					}
					d.containers.mu.Unlock()
				}
			}
		}

	}
	if name, _ := world.StateOwner(blk); name == "spawner" {
		// A placed spawner's block entity starts at BaseSpawner's
		// defaults; the command's tag loads over them.
		if g := s.spawnerAt(d, pos); g != nil && tag != nil {
			if m, ok := snbtToValue(tag).(map[string]any); ok {
				for k, v := range m {
					g.fields[k] = v
				}
			}
		}
	}
	if tag != nil && isBeeNestBlock(blk) {
		d.genericBE[pos].rememberHiveKeys(tag)
	}
	// Success is the real server's component, three plain ints - which
	// is what /item's own fixture setup compares.
	// onPlace can consume its input (powered TNT); that remains a
	// successful placement even when the final cell equals the old one.
	unchanged := !skipPlace && !placementChanged
	if unchanged && tag != nil {
		currentData, _ := s.blockEntitySaveMap(d, pos)
		unchanged = reflect.DeepEqual(previousData, currentData)
	}
	if unchanged {
		r := componentReply(commandError("commands.setblock.failed"))
		r.result, r.hasResult = 0, true
		return r
	}
	r := opsEchoReply(translatable("commands.setblock.success", int32(x), int32(y), int32(z)))
	r.result, r.hasResult = 1, true
	return r
}

// broadcastChunk resends one column to every play-stage session holding
// it in dimension d.
func (s *Server) broadcastChunk(d *dimension, cx, cz int) {
	chunk := encodeChunk(d, cx, cz, s.chunkClientBlockEntities(d, cx, cz))
	light := encodeLightFor(d, cx, cz)
	s.sessions.Range(func(_, v any) bool {
		sess := v.(*Session)
		if sess.state.Load() != StatePlay || sess.dimName() != d.name || !sess.hasChunk(cx, cz) {
			return true
		}
		_ = sess.write(sess.ids().PlayChunkData, chunk)
		_ = sess.write(sess.ids().PlayUpdateLight, light)
		return true
	})
}

// registerBuiltins adds vanilla-subset commands that are always present:
// /help, /list, /pos, /setblock, /tp, /kick, /save-all, /stop. Plugin
// commands registered later may override these names.
func (s *Server) registerBuiltins() {
	s.registerOps()
	s.registerAdvancementCommand()
	s.commands.Register("help", func(player string, args []string) string {
		return "Commands: " + strings.Join(s.helpNames(), ", ")
	})
	s.commands.Register("pos", func(player string, args []string) string {
		sess := s.findSessionByName(player)
		if sess == nil {
			return "Unknown player"
		}
		x, y, z, yaw, pitch, _ := sess.Pos()
		return fmt.Sprintf("%.2f %.2f %.2f yaw=%.1f pitch=%.1f", x, y, z, yaw, pitch)
	})
	s.registerComponentCommand("setblock", func(player string, args []string) reply {
		return s.runSetblock(player, args)
	})
	s.registerComponentCommand("give", func(player string, args []string) reply {
		return s.runGive(player, args)
	})
	s.registerComponentCommand("summon", func(player string, args []string) reply {
		return s.runSummon(player, args)
	})
	// /execute forwards whatever the inner command produced, component
	// or text, so the inner reply reaches the client unchanged.
	s.registerComponentCommand("execute", func(player string, args []string) reply {
		return s.runExecute(player, args)
	})
	s.registerTextCommands()
	s.registerUtilCommands()
	s.registerSpawnCommands()
	s.registerGameRuleCommand()
	s.registerAdminCommands()
	s.registerTagCommand()
	s.registerWorldBorder()
	s.registerBossbar()
	s.registerRaidCommand()
	registerFxCommands(s)
	registerMiscCommands(s)
	s.registerEntCommands()
	s.registerInvCommands()
	s.registerWorldStateCommands()
	s.registerAdminTwoCommands()
	s.registerComponentCommand("scoreboard", func(player string, args []string) reply {
		return s.runScoreboard(player, args)
	})
	s.registerComponentCommand("kill", func(player string, args []string) reply {
		return s.runKill(player, args)
	})
}

// runGive implements /give [target] <item> [count]: the item joins the
// target's inventory through the normal pickup path, syncing the slots,
// and the reply is vanilla's commands.give.success.single component.
// A leading token that resolves as a target (@s or a player name) is
// the recipient; without one the sender receives the item.
func (s *Server) runGive(player string, args []string) reply {
	sess := s.findSessionByName(player)
	if len(args) > 0 {
		if ts := s.resolveTarget(player, args[0]); ts != nil {
			sess = ts
			args = args[1:]
		} else if sess == nil || giveUsesExplicitItem(args) {
			return componentReply(commandError("argument.entity.notfound.player"))
		}
	}
	if len(args) == 0 {
		return reply{text: "Usage: /give [target] <item> [count]"}
	}
	st, r, ok := s.parseItemStackMode(args, 1, true)
	if !ok {
		return r
	}
	max := st.stackLimit()
	// The hover describes one item, even when the count spans several stacks.
	label := itemBrackets(st.withCount(1))
	if st.Count > max*100 {
		// commands.give.failed.toomanyitems — the cap is 100 stacks.
		return componentReply(commandError("commands.give.failed.toomanyitems", nestedCompound{key: "", value: max * 100}, label))
	}
	for remaining := st.Count; !st.Empty() && remaining > 0; {
		k := remaining
		if k > max {
			k = max
		}
		chunk := st.withCount(k)
		remaining -= k
		if sess.ver.Protocol == ProtocolVersion {
			s.giveStack(sess, chunk)
			continue
		}
		remainder, _ := sess.addStackToSlots(chunk, false)
		if !remainder.Empty() {
			// Vanilla GiveCommand.giveItem: the leftover drops at the
			// player (no pickup delay, Owner set to the recipient).
			if e := s.dropPlayerItem(sess, remainder, false); e != nil {
				e.PickupDelay = 0
				e.Owner = sess.getUUID()
				e.HasOwner = true
			}
		} else if e := s.dropPlayerItem(sess, chunk.withCount(1), false); e != nil {
			// Fully added chunks still spawn a fake visual toss —
			// makeFakeItem = never pick up, despawn next tick.
			e.FakeItem = true
		}
	}
	if sess.ver.Protocol != ProtocolVersion {
		_ = s.sendContainerContent(sess)
	}
	return reply{styled: true, opsEcho: true, comp: translatable("commands.give.success.single",
		nestedCompound{key: "", value: st.Count},
		label,
		s.entityTargetComponent(sess),
	)}
}

// An item in the second argument identifies the explicit-target form.
// A count in that position belongs to the in-game item shorthand.
func giveUsesExplicitItem(args []string) bool {
	if len(args) < 2 {
		return false
	}
	item, _, _ := strings.Cut(args[1], "[")
	_, ok := world.ItemID(shortItemName(normalizeItemName(item)))
	return ok
}

// snbtItems parses a container block entity's `Items` list — the
// {Slot, id, count} compounds a setblock tag carries — into per-slot
// stacks, retaining the item components supported by the common item decoder.
func snbtItems(tag *snbtTag) map[int]ItemStack {
	list, ok := tag.vals["Items"]
	if !ok || list.kind != snbtList {
		return nil
	}
	out := map[int]ItemStack{}
	for _, e := range list.items {
		if e.kind != snbtCompound {
			continue
		}
		sv, ok := e.vals["Slot"]
		if !ok || sv.kind != snbtNumber {
			continue
		}
		slot, err := strconv.Atoi(strings.TrimRight(sv.num, "bBsSiIlLfFdD"))
		if err != nil || slot < 0 || slot > 255 {
			continue
		}
		iv, ok := e.vals["id"]
		if !ok || iv.kind != snbtString {
			continue
		}
		id, ok := world.ItemID(strings.TrimPrefix(iv.str, "minecraft:"))
		if !ok {
			continue
		}
		count := int32(1)
		if cv, ok := e.vals["count"]; ok && cv.kind == snbtNumber {
			if n, cerr := strconv.Atoi(strings.TrimRight(cv.num, "bBsSiIlLfFdD")); cerr == nil {
				count = int32(n)
			}
		}
		stack := ItemStack{ID: id, Count: count}
		if components, ok := e.vals["components"]; ok && components.kind == snbtCompound {
			stack = modeledItemComponents(stack, snbtToValue(components).(map[string]any))
		}
		out[slot] = stack
	}
	return out
}
