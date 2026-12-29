package server

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"mc-go/internal/protocol"
	"mc-go/internal/world"
)

// attrMod is one /attribute modifier instance: amount plus operation.
type attrMod struct {
	value float64
	op    int // 0 add_value, 1 add_multiplied_base, 2 add_multiplied_total
	// permanent mirrors vanilla's permanentModifiers map — only
	// permanent modifiers serialize into the attributes save list;
	// transient ones (powder_snow frost, drinking) still reach the
	// wire and the effective value.
	permanent bool
}

// playerAttrBases is vanilla's player attribute supplier —
// DefaultAttributes registers Player.createAttributes for the player
// entity type; see entityattr_gen.go.
var playerAttrBases = entityAttrBases["player"]

// livingAttrMembers is vanilla's LivingEntity.createLivingAttributes
// member set — every living entity's supplier carries these, each at
// its registered default (the builder uses the one-argument add).
var livingAttrMembers = []string{
	"air_drag_modifier", "armor", "armor_toughness", "attack_knockback",
	"below_name_distance", "bounciness", "burning_time", "camera_distance",
	"entity_interaction_range", "explosion_knockback_resistance",
	"fall_damage_multiplier", "friction_modifier", "gravity",
	"jump_strength", "knockback_resistance", "max_absorption",
	"max_health", "movement_efficiency", "movement_speed",
	"name_tag_distance", "oxygen_bonus", "safe_fall_distance", "scale",
	"step_height", "water_movement_efficiency", "waypoint_transmit_range",
}

// livingAttrBases is the generic living-entity supplier — the living
// member set at registered defaults, used only for living entities
// whose type has no generated table.
var livingAttrBases = func() map[string]float64 {
	m := map[string]float64{}
	for _, a := range livingAttrMembers {
		m[a] = attrRegisteredDefaults[a]
	}
	return m
}()

// mobAttrBases contains the per-type bases reported by the public
// attribute supplier getters (entityattr_gen.go).
var mobAttrBases = entityAttrBases

func (s *Server) registerAdminTwoCommands() {
	s.registerComponentCommand("stopwatch", func(player string, args []string) reply {
		return s.runStopwatch(player, args)
	})
	s.registerComponentCommand("return", func(player string, args []string) reply {
		return s.runReturn(player, args)
	})
	s.registerComponentCommand("schedule", func(player string, args []string) reply {
		return s.runSchedule(player, args)
	})
	s.registerComponentCommand("function", func(player string, args []string) reply {
		return s.runFunction(player, args)
	})
	s.registerComponentCommand("fetchprofile", func(player string, args []string) reply {
		return s.runFetchProfile(player, args)
	})
	s.registerComponentCommand("attribute", func(player string, args []string) reply {
		return s.runAttribute(player, args)
	})
	s.registerComponentCommand("dialog", func(player string, args []string) reply {
		return s.runDialog(player, args)
	})
	s.registerComponentCommand("locate", func(player string, args []string) reply {
		return s.runLocate(player, args)
	})
	s.registerComponentCommand("place", func(player string, args []string) reply {
		return s.runPlace(player, args)
	})
	s.registerComponentCommand("clone", func(player string, args []string) reply {
		return s.runClone(player, args)
	})
	s.registerComponentCommand("loot", func(player string, args []string) reply {
		return s.runLoot(player, args)
	})
}

// normalizeID applies the vanilla resource-location default:
// a name without a namespace is minecraft:<name>.
func normalizeID(name string) string {
	if strings.Contains(name, ":") {
		return name
	}
	return "minecraft:" + name
}

// ---- stopwatch ----

func (s *Server) runStopwatch(player string, args []string) reply {
	if len(args) == 0 {
		return errTokenEnd("command.unknown.command", 0)
	}
	switch args[0] {
	case "create":
		if len(args) < 2 {
			return errTokenEnd("command.unknown.command", 2)
		}
		if strings.HasPrefix(args[1], `"`) || strings.HasPrefix(args[1], `'`) {
			return errToken("command.expected.separator", 2)
		}
		if len(args) > 2 {
			return errToken("command.unknown.argument", 3)
		}
		id := normalizeID(args[1])
		s.stopwatchMu.Lock()
		defer s.stopwatchMu.Unlock()
		if s.stopwatches == nil {
			s.stopwatches = map[string]time.Time{}
		}
		if _, ok := s.stopwatches[id]; ok {
			return componentReply(commandError("commands.stopwatch.already_exists", id))
		}
		s.stopwatches[id] = time.Now()
		return opsEchoReply(translatable("commands.stopwatch.create.success", id))
	case "query", "restart", "remove":
		if len(args) < 2 {
			return errTokenEnd("command.unknown.command", 2)
		}
		if len(args) > 2 {
			return errToken("command.unknown.argument", 3)
		}
		id := normalizeID(args[1])
		s.stopwatchMu.Lock()
		defer s.stopwatchMu.Unlock()
		start, ok := s.stopwatches[id]
		if !ok {
			return componentReply(commandError("commands.stopwatch.does_not_exist", id))
		}
		switch args[0] {
		case "query":
			return componentReply(translatable("commands.stopwatch.query",
				nestedCompound{key: "", value: id},
				nestedCompound{key: "", value: time.Since(start).Seconds()}))
		case "restart":
			s.stopwatches[id] = time.Now()
			return opsEchoReply(translatable("commands.stopwatch.restart.success", id))
		default:
			delete(s.stopwatches, id)
			return opsEchoReply(translatable("commands.stopwatch.remove.success", id))
		}
	}
	return errToken("command.unknown.argument", 1)
}

// ---- return ----

// runReturn is /return: unwinds the current function frame (if any) and
// delivers `return <int>`, `return fail`, or `return run <cmd>` to both the
// caller's execute-store callback and the enclosing function frame.
func (s *Server) runReturn(player string, args []string) reply {
	if len(args) == 0 {
		return errTokenEnd("command.unknown.command", 0)
	}
	if args[0] == "run" {
		if len(args) < 2 {
			return errTokenEnd("command.unknown.command", 2)
		}
		inner := args[1:]
		level := s.permissionLevel(player)
		if frame := s.commandFrame(player); frame != nil {
			level = frame.level
		}
		if level < commandLevel(inner[0]) || !s.commandExists(inner[0]) {
			return errToken("command.unknown.argument", 2)
		}
		q := s.functionExecution
		var createdQ bool
		if q == nil {
			q = &functionExecution{remaining: s.gameRuleInt("minecraft:max_command_sequence_length")}
			s.functionExecution = q
			createdQ = true
			defer func() {
				if createdQ {
					s.functionExecution = nil
				}
			}()
		}
		frame := q.currentFrame
		if frame != nil {
			q.discardAtDepth(frame.discardDepth)
		}
		prevReturnRun := q.inReturnRun
		q.inReturnRun = true
		r, ok := s.runCommandAt(player, level, inner[0], inner[1:])
		q.inReturnRun = prevReturnRun
		if !ok {
			return errToken("command.unknown.argument", 2)
		}
		if r.fail != nil {
			return r
		}
		failure := r.outcome == commandFailed || r.comp.commandFailure
		success := !failure && (r.outcome == commandSucceeded || r.hasResult)
		if frame != nil && !frame.returned {
			if success {
				val := r.result
				if !r.hasResult {
					val = 1
				}
				frame.deliver(true, val)
			} else {
				frame.deliver(false, 0)
			}
		}
		if success && !r.hasResult {
			r.hasResult = true
			r.result = 1
		} else if failure {
			r.hasResult = true
			r.result = 0
			r.outcome = commandFailed
		}
		return r
	}
	if args[0] == "fail" {
		if len(args) > 1 {
			return errToken("command.unknown.argument", 2)
		}
		if q := s.functionExecution; q != nil && q.currentFrame != nil {
			frame := q.currentFrame
			frame.deliver(false, 0)
			q.discardAtDepth(frame.discardDepth)
		}
		return reply{hasResult: true, result: 0, outcome: commandFailed}
	}
	v, err := strconv.ParseInt(args[0], 10, 32)
	if err != nil {
		return errToken("parsing.int.expected", 1)
	}
	if len(args) > 1 {
		return errToken("command.unknown.argument", 2)
	}
	if q := s.functionExecution; q != nil && q.currentFrame != nil {
		frame := q.currentFrame
		frame.deliver(true, int(v))
		q.discardAtDepth(frame.discardDepth)
	}
	return reply{hasResult: true, result: int(v), outcome: commandSucceeded}
}

// ---- schedule ----

// runSchedule delegates to the independent world-age function queue.
func (s *Server) runSchedule(player string, args []string) reply {
	return s.runFunctionSchedule(args)
}

// ---- function ----

func (s *Server) runFunction(player string, args []string) reply {
	if len(args) == 0 {
		return errTokenEnd("command.unknown.command", 0)
	}
	fn := normalizeID(args[0])
	isTag := strings.HasPrefix(args[0], "#")
	if isTag {
		var ok bool
		fn, ok = jigsawIdentifier(args[0][1:])
		if !ok {
			return errToken("argument.id.invalid", 1)
		}
		if len(s.functionTags[fn]) == 0 {
			// Still reject parse errors before runtime empty-tag errors.
			if len(args) > 1 {
				if _, bad := s.parseFunctionArguments(player, args[1:]); bad != nil && bad.fail != nil {
					return *bad
				}
			}
			return s.runFunctionTagWithArgs(player, fn, nil)
		}
	} else if _, ok := s.functions[fn]; !ok {
		if len(args) > 1 {
			if _, bad := s.parseFunctionArguments(player, args[1:]); bad != nil && bad.fail != nil {
				return *bad
			}
		}
		r := componentReply(commandError("arguments.function.unknown", fn))
		r.hasResult = true
		r.outcome = commandFailed
		return r
	}
	fnArgs, bad := s.parseFunctionArguments(player, args[1:])
	if bad != nil {
		return *bad
	}
	if isTag {
		return s.runFunctionTagWithArgs(player, fn, fnArgs)
	}
	// Suppress body feedback and retain the invocation source. Runtime
	// failures consume their action and allow following commands to run.
	res := s.executeFunctionCall(player, []string{fn}, fnArgs, true)
	return functionCallReply(translatable("commands.function.scheduled.single", fn), res)
}

// ---- fetchprofile ----

// uuidInts renders a 16-byte uuid as the [I;a,b,c,d] int array vanilla
// embeds in profile SNBT.
func uuidInts(u [16]byte) []int32 {
	return []int32{
		int32(u[0])<<24 | int32(u[1])<<16 | int32(u[2])<<8 | int32(u[3]),
		int32(u[4])<<24 | int32(u[5])<<16 | int32(u[6])<<8 | int32(u[7]),
		int32(u[8])<<24 | int32(u[9])<<16 | int32(u[10])<<8 | int32(u[11]),
		int32(u[12])<<24 | int32(u[13])<<16 | int32(u[14])<<8 | int32(u[15]),
	}
}

// profileActions builds the four bracketed action components vanilla's
// fetchprofile success reply packs into its second argument.
func profileActions(profileSNBT string, u [16]byte, name string) component {
	spacer := component{emptyKey: " ", forceCompound: true}
	inner := component{extra: []component{
		{translate: "chat.square_brackets", with: []any{component{
			copyTo:    profileSNBT,
			color:     "green",
			translate: "commands.fetchprofile.copy_component",
		}}},
		spacer,
		{translate: "chat.square_brackets", with: []any{component{
			runCmd:    "give @s minecraft:player_head[profile=" + profileSNBT + "]",
			color:     "green",
			translate: "commands.fetchprofile.give_item",
		}}},
		spacer,
		{translate: "chat.square_brackets", with: []any{component{
			runCmd:    "summon minecraft:mannequin ~ ~ ~ {profile:" + profileSNBT + "}",
			color:     "green",
			translate: "commands.fetchprofile.summon_mannequin",
		}}},
		spacer,
		{translate: "chat.square_brackets", with: []any{component{
			copyTo:    "{player:" + profileSNBT + "}",
			color:     "green",
			translate: "commands.fetchprofile.copy_text",
			with: []any{map[string]any{
				"color":  "white",
				"player": map[string]any{"id": uuidInts(u), "name": name},
			}},
		}}},
	}}
	return inner
}

func (s *Server) runFetchProfile(player string, args []string) reply {
	if len(args) == 0 {
		return errTokenEnd("command.unknown.command", 0)
	}
	sender := s.findSessionByName(player)
	switch args[0] {
	case "name":
		if len(args) < 2 {
			return errTokenEnd("command.unknown.command", 2)
		}
		if len(args) > 2 {
			return errToken("command.unknown.argument", 3)
		}
		// Offline server: names that are not Mojang profiles fail the
		// lookup, matching vanilla when the API has no such profile.
		return componentReply(commandError("commands.fetchprofile.name.failure", args[1]))
	case "id":
		if len(args) < 2 {
			return errTokenEnd("command.unknown.command", 2)
		}
		if len(args) > 2 {
			return errToken("command.unknown.argument", 3)
		}
		return componentReply(commandError("commands.fetchprofile.id.failure", args[1]))
	case "entity":
		if len(args) < 2 {
			return errTokenEnd("command.unknown.command", 2)
		}
		if len(args) > 2 {
			return errToken("command.unknown.argument", 3)
		}
		t, rep := s.resolveSingleEntity(sender, args[1], 2)
		if rep != nil {
			return *rep
		}
		if t.sess == nil {
			return componentReply(commandError("commands.fetchprofile.no_profile", t.nameComp()))
		}
		return componentReply(playerProfileComponent(t.sess))
	}
	return errToken("command.unknown.argument", 1)
}

func playerProfileComponent(player *Session) component {
	u := player.getUUID()
	name := player.getName()
	ints := uuidInts(u)
	profileSNBT := fmt.Sprintf("{id:[I;%d,%d,%d,%d],name:%q}", ints[0], ints[1], ints[2], ints[3], name)
	return translatable("commands.fetchprofile.entity.success", playerChatComponent(player), profileActions(profileSNBT, u, name))
}

// ---- attribute ----

// attrNameArg renders the entity-name argument attribute replies use:
// a player's bare name or the mob type translation — not the hover
// name component /item-style replies carry.
func attrNameArg(t *dataEntity) any {
	if t.sess != nil {
		return t.sess.getName()
	}
	if t.mob.CustomName != "" {
		return t.mob.CustomName
	}
	n, _ := EntityTypeName(t.mob.Type)
	return component{translate: "entity.minecraft." + n}
}

// attrInstance resolves the entity's base for an attribute and whether
// the entity carries the attribute at all.
func (s *Server) attrInstance(t *dataEntity, name string) (e *Entity, base float64, has bool) {
	e = s.entityPtr(t)
	if e == nil {
		return nil, 0, false
	}
	var table map[string]float64
	if t.sess != nil {
		table = playerAttrBases
	} else if n, ok := EntityTypeName(e.Type); ok {
		table = mobAttrBases[n]
	}
	base, has = table[name]
	if !has {
		if v, ok2 := livingAttrBases[name]; ok2 && (t.sess != nil || e.Living) {
			base, has = v, true
		}
	}
	if v, ok := e.AttrBase[name]; ok {
		base, has = v, true
	}
	return e, base, has
}

// attrValue applies add_value first, then uses that sum as the shared
// base for every multiplied_base modifier. multiplied_total scales the
// running total. Modifier iteration order within each pass is unchanged.
func attrValue(base float64, mods map[string]attrMod) float64 {
	if len(mods) == 0 {
		return base
	}
	v := base
	for pass := 0; pass < 3; pass++ {
		if pass == 1 {
			base = v
		}
		ids := make([]string, 0, len(mods))
		for id, m := range mods {
			if m.op == pass {
				ids = append(ids, id)
			}
		}
		for _, id := range ids {
			switch pass {
			case 0:
				v += mods[id].value
			case 1:
				v += float64(base * mods[id].value)
			default:
				v *= 1 + mods[id].value
			}
		}
	}
	return v
}

func (s *Server) runAttribute(player string, args []string) (out reply) {
	defer func() { out = finishAttributeReply(out) }()
	sender := s.findSessionByName(player)
	if len(args) == 0 {
		return errTokenEnd("command.unknown.command", 0)
	}
	if len(args) < 3 {
		return errTokenEnd("command.unknown.command", len(args)+1)
	}
	// The attribute resource argument is validated at parse time, so a
	// bad name wins over a runtime entity miss.
	attr := normalizeID(args[1])
	short := strings.TrimPrefix(attr, "minecraft:")
	if !attributeNames[short] {
		return errTokenEnd("argument.resource.not_found", 2, attr, "minecraft:attribute")
	}
	attrComp := component{translate: "attribute.name." + strings.ReplaceAll(short, ":", ".")}
	t, rep := s.resolveSingleEntity(sender, args[0], 1)
	if rep != nil {
		return *rep
	}
	e, base, has := s.attrInstance(t, short)
	if !has {
		return componentReply(commandError("commands.attribute.failed.no_attribute",
			attrNameArg(t), attrComp))
	}
	nameArg := attrNameArg(t)
	sub := args[2]
	switch sub {
	case "get":
		scale, bad := attributeScale(args, 3)
		if bad != nil {
			return *bad
		}
		value := sanitizeAttributeValue(short, attrValue(base, e.AttrMods[short]))
		return attributeQueryReply(translatable("commands.attribute.value.get.success",
			attrComp, nameArg, nestedCompound{key: "", value: attributeTagDouble(value)}), value, scale)
	case "base":
		if len(args) < 4 {
			return errTokenEnd("command.unknown.command", 4)
		}
		switch args[3] {
		case "get":
			scale, bad := attributeScale(args, 4)
			if bad != nil {
				return *bad
			}
			return attributeQueryReply(translatable("commands.attribute.base_value.get.success",
				attrComp, nameArg, nestedCompound{key: "", value: attributeTagDouble(base)}), base, scale)
		case "set":
			if len(args) < 5 {
				return errTokenEnd("command.unknown.command", 5)
			}
			v, bad := attributeNumber(args[4], 5)
			if bad != nil {
				return *bad
			}
			if len(args) > 5 {
				return errToken("command.unknown.argument", 6)
			}
			// Setting even the default creates the instance. A later equal
			// value leaves both the raw base (including its sign) and the
			// current set of pending updates alone.
			if v == base {
				e.markAttrTouched(short)
			} else {
				if e.AttrBase == nil {
					e.AttrBase = map[string]float64{}
				}
				e.AttrBase[short] = v
				e.markAttrDirty(short)
			}
			return opsEchoReply(translatable("commands.attribute.base_value.set.success",
				attrComp, nameArg, nestedCompound{key: "", value: attributeTagDouble(v)}))
		case "reset":
			if len(args) > 4 {
				return errToken("command.unknown.argument", 5)
			}
			def := base
			if t.sess != nil {
				def = playerAttrBases[short]
			} else if n, ok := EntityTypeName(e.Type); ok {
				def = mobAttrBases[n][short]
			}
			// Reset never creates a new instance.
			if base != def {
				delete(e.AttrBase, short)
				e.markAttrDirty(short)
			}
			return opsEchoReply(translatable("commands.attribute.base_value.reset.success",
				attrComp, nameArg, nestedCompound{key: "", value: attributeTagDouble(def)}))
		}
		return errToken("command.unknown.argument", 4)
	case "modifier":
		if len(args) < 4 {
			return errTokenEnd("command.unknown.command", 4)
		}
		switch args[3] {
		case "add":
			if len(args) < 7 {
				return errTokenEnd("command.unknown.command", len(args)+1)
			}
			id, bad := attributeModifierID(args[4], 5)
			if bad != nil {
				return *bad
			}
			v, bad := attributeNumber(args[5], 6)
			if bad != nil {
				return *bad
			}
			var op int
			switch args[6] {
			case "add_value":
				op = 0
			case "add_multiplied_base":
				op = 1
			case "add_multiplied_total":
				op = 2
			default:
				return errToken("command.unknown.argument", 7)
			}
			if len(args) > 7 {
				return errToken("command.unknown.argument", 8)
			}
			if e.AttrMods == nil {
				e.AttrMods = map[string]map[string]attrMod{}
			}
			mods := e.AttrMods[short]
			if mods == nil {
				mods = map[string]attrMod{}
				e.AttrMods[short] = mods
			}
			if _, dup := mods[id]; dup {
				return componentReply(commandError("commands.attribute.failed.modifier_already_present",
					nestedCompound{key: "", value: id}, attrComp, nameArg))
			}
			mods[id] = attrMod{value: v, op: op, permanent: true}
			e.markAttrDirty(short)
			return opsEchoReply(translatable("commands.attribute.modifier.add.success",
				nestedCompound{key: "", value: id}, attrComp, nameArg))
		case "remove":
			if len(args) < 5 {
				return errTokenEnd("command.unknown.command", 5)
			}
			id, bad := attributeModifierID(args[4], 5)
			if bad != nil {
				return *bad
			}
			if len(args) > 5 {
				return errToken("command.unknown.argument", 6)
			}
			// Removal requests a writable instance before testing for the
			// modifier. A failed read-only lookup does not.
			e.markAttrTouched(short)
			mods := e.AttrMods[short]
			if _, ok := mods[id]; !ok {
				return componentReply(commandError("commands.attribute.failed.no_modifier",
					attrComp, nameArg, nestedCompound{key: "", value: id}))
			}
			delete(mods, id)
			e.markAttrDirty(short)
			return opsEchoReply(translatable("commands.attribute.modifier.remove.success",
				nestedCompound{key: "", value: id}, attrComp, nameArg))
		case "value":
			if len(args) < 6 || args[4] != "get" {
				if len(args) >= 5 && args[4] != "get" {
					return errToken("command.unknown.argument", 5)
				}
				return errTokenEnd("command.unknown.command", len(args)+1)
			}
			id, bad := attributeModifierID(args[5], 6)
			if bad != nil {
				return *bad
			}
			scale, bad := attributeScale(args, 6)
			if bad != nil {
				return *bad
			}
			m, ok := e.AttrMods[short][id]
			if !ok {
				return componentReply(commandError("commands.attribute.failed.no_modifier",
					attrComp, nameArg, nestedCompound{key: "", value: id}))
			}
			return attributeQueryReply(translatable("commands.attribute.modifier.value.get.success",
				nestedCompound{key: "", value: id}, attrComp, nameArg,
				nestedCompound{key: "", value: attributeTagDouble(m.value)}), m.value, scale)
		}
		return errToken("command.unknown.argument", 4)
	}
	return errToken("command.unknown.argument", 3)
}

// ---- dialog ----

func (s *Server) runDialog(player string, args []string) reply {
	sender := s.findSessionByName(player)
	if len(args) == 0 {
		return errTokenEnd("command.unknown.command", 0)
	}
	switch args[0] {
	case "show":
		if len(args) < 3 {
			return errTokenEnd("command.unknown.command", len(args)+1)
		}
		// The entity argument parses before the dialog one, so a
		// players-only failure on it wins; a runtime entity miss waits
		// until after the dialog id validates.
		if specErr := playerSelectorParse(args[1]); specErr != nil {
			return *specErr
		}
		dlg := normalizeID(args[2])
		if !dialogNames[strings.TrimPrefix(dlg, "minecraft:")] {
			return errTokenEnd("argument.resource_or_id.no_such_element", 3, dlg, "minecraft:dialog")
		}
		if len(args) > 3 {
			return errToken("command.unknown.argument", 4)
		}
		targets, rep := s.selectPlayers(sender, args[1], 1)
		if rep != nil {
			return *rep
		}
		// The show_dialog holder lands before the echo — vanilla's
		// DialogCommand runs the packet send inside the command's own
		// source step, ahead of its sendSuccess chat.
		for _, t := range targets {
			profile, err := t.javaProfile()
			id := int32(-1)
			if err == nil {
				id = profile.registryEntryID("minecraft:dialog", dlg)
			}
			if err != nil || id < 0 {
				t.closeQueue()
				continue
			}
			var b protocol.Buffer
			b.VarInt(id + 1)
			_ = t.write(t.ids().PlayShowDialog, b.Bytes())
		}
		if len(targets) == 1 {
			return opsEchoReply(translatable("commands.dialog.show.single",
				(&dataEntity{sess: targets[0]}).nameComp()))
		}
		return opsEchoReply(translatable("commands.dialog.show.multiple", int32(len(targets))))
	case "clear":
		if len(args) < 2 {
			return errTokenEnd("command.unknown.command", 2)
		}
		targets, rep := s.selectPlayers(sender, args[1], 1)
		if rep != nil {
			return *rep
		}
		if len(args) > 2 {
			return errToken("command.unknown.argument", 3)
		}
		for _, t := range targets {
			_ = t.write(t.ids().PlayClearDialog, nil)
		}
		if len(targets) == 1 {
			return opsEchoReply(translatable("commands.dialog.clear.single",
				(&dataEntity{sess: targets[0]}).nameComp()))
		}
		return opsEchoReply(translatable("commands.dialog.clear.multiple", int32(len(targets))))
	}
	return errToken("command.unknown.argument", 1)
}

// playerSelectorParse replays the parse-time part of a players-only
// entity argument: selector syntax plus the @e rejection. Name and
// allowed-selector lookups stay a runtime concern for selectPlayers.
func playerSelectorParse(tok string) *reply {
	if len(tok) == 0 || tok[0] != '@' {
		return nil
	}
	spec, serr := parseSelector(tok, 2)
	if serr != nil {
		return serr
	}
	if spec.variable == 'e' {
		r := errToken("argument.player.entities", 0)
		return &r
	}
	return nil
}

// ---- locate ----

// reslocRead consumes the resource-location charset [a-z0-9_./-] plus
// ':' — the same characters vanilla's ResourceLocation.read accepts —
// and reports how much of s is readable.
func reslocRead(s string) int {
	i := 0
	for i < len(s) {
		c := s[i]
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') ||
			c == '_' || c == '/' || c == '.' || c == '-' || c == ':' {
			i++
			continue
		}
		break
	}
	return i
}

// reslocID normalizes a fully-read resource token into "ns:path" form
// (ns defaults to minecraft). It reports false when the id is
// malformed — more than one ':', or a namespace/path char outside its
// allowed set — which vanilla reports as argument.id.invalid.
func reslocID(tok string) (string, bool) {
	ns, path := "minecraft", tok
	if i := strings.IndexByte(tok, ':'); i >= 0 {
		ns, path = tok[:i], tok[i+1:]
		if strings.IndexByte(path, ':') >= 0 {
			return "", false
		}
	}
	for i := 0; i < len(ns); i++ {
		c := ns[i]
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '_' && c != '.' && c != '-' {
			return "", false
		}
	}
	for i := 0; i < len(path); i++ {
		c := path[i]
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '_' && c != '/' && c != '.' && c != '-' {
			return "", false
		}
	}
	return ns + ":" + path, true
}

// reslocPrefixID renders a partially-consumed resource token the way
// the resource.not_found error prints it: the valid prefix gets the
// implied minecraft namespace when it has no ':'.
func reslocPrefixID(prefix string) string {
	if strings.IndexByte(prefix, ':') >= 0 {
		return prefix
	}
	return "minecraft:" + prefix
}

// tagsets used by /locate: the registry-tag names that exist in vanilla
// 26.2 (a missing tag fails differently than a tag that simply does not
// match anything nearby).
var structureTagNames = map[string]bool{
	"cats_spawn_as_black": true, "cats_spawn_in": true, "dolphin_located": true,
	"eye_of_ender_located": true, "mineshaft": true, "ocean_ruin": true,
	"on_desert_village_maps": true, "on_jungle_explorer_maps": true,
	"on_ocean_explorer_maps": true, "on_plains_village_maps": true,
	"on_savanna_village_maps": true, "on_snowy_village_maps": true,
	"on_swamp_explorer_maps": true, "on_taiga_village_maps": true,
	"on_treasure_maps": true, "on_trial_chambers_maps": true,
	"on_woodland_explorer_maps": true, "ruined_portal": true,
	"shipwreck": true, "village": true,
}

var poiTagNames = map[string]bool{
	"acquirable_job_site": true, "bee_home": true, "village": true,
}

func (s *Server) runLocate(player string, args []string) reply {
	if len(args) == 0 {
		return errTokenEnd("command.unknown.command", 0)
	}
	switch args[0] {
	case "structure":
		if len(args) < 2 {
			return errTokenEnd("command.unknown.command", 2)
		}
		tok := args[1]
		tag := strings.HasPrefix(tok, "#")
		body := strings.TrimPrefix(tok, "#")
		if n := reslocRead(body); n < len(body) {
			return errTokenOff("command.expected.separator", 2, len(tok)-len(body)+n)
		}
		id, ok := reslocID(body)
		if !ok {
			return errToken("argument.id.invalid", 2)
		}
		if len(args) > 2 {
			return errToken("command.unknown.argument", 3)
		}
		short := strings.TrimPrefix(id, "minecraft:")
		printable := id
		if tag {
			printable = "#" + id
			if !structureTagNames[short] {
				return componentReply(commandError("commands.locate.structure.invalid", printable))
			}
		} else if !structureNames[short] {
			return componentReply(commandError("commands.locate.structure.invalid", printable))
		}
		return s.locateStructure(player, short, tag, printable)
	case "biome":
		if len(args) < 2 {
			return errTokenEnd("command.unknown.command", 2)
		}
		profile, _ := s.javaProfileFor(ProtocolVersion)
		predicate, err := profile.parseBiomeArgument(args[1], 2, true)
		if err != nil {
			return *err
		}
		if len(args) > 2 {
			return errToken("command.unknown.argument", 3)
		}
		return s.locateBiome(player, predicate)
	case "poi":
		if len(args) < 2 {
			return errTokenEnd("command.unknown.command", 2)
		}
		tok := args[1]
		reg := "minecraft:point_of_interest_type"
		tag := strings.HasPrefix(tok, "#")
		body := strings.TrimPrefix(tok, "#")
		n := reslocRead(body)
		if n < len(body) {
			if !tag && body == tok && tok[n] == '#' {
				return errTokenOff("command.expected.separator", 2, n)
			}
			key := "argument.resource.not_found"
			off := n
			if tag {
				key = "argument.resource_tag.not_found"
				off = n + 1
			}
			return errTokenOff(key, 2, off, reslocPrefixID(body[:n]), reg)
		}
		id, ok := reslocID(body)
		if !ok {
			return errToken("argument.id.invalid", 2)
		}
		if len(args) > 2 {
			return errToken("command.unknown.argument", 3)
		}
		short := strings.TrimPrefix(id, "minecraft:")
		if tag {
			if !poiTagNames[short] {
				return errTokenEnd("argument.resource_tag.not_found", 2, id, reg)
			}
			return componentReply(commandError("commands.locate.poi.not_found", "#"+id))
		}
		if !poiNames[short] {
			return errTokenEnd("argument.resource.not_found", 2, id, reg)
		}
		return componentReply(commandError("commands.locate.poi.not_found", id))
	}
	return errToken("command.unknown.argument", 1)
}

// locatePosComp is the clickable coordinates component locate
// replies embed: green [x, y, z] suggesting a teleport.
// The y is text: the biome result's number, or "~" for a structure
// (LocateCommand.showLocateResult).
func locatePosComp(x int32, y string, z int32) component {
	return component{
		click: "/tp @s " + strconv.Itoa(int(x)) + " " + y + " " + strconv.Itoa(int(z)),
		color: "green",
		hover: map[string]any{
			"action": "show_text",
			"value":  map[string]any{"translate": "chat.coordinates.tooltip"},
		},
		translate: "chat.square_brackets",
		with: []any{component{translate: "chat.coordinates", with: []any{
			nestedCompound{key: "", value: x},
			nestedCompound{key: "", value: y},
			nestedCompound{key: "", value: z},
		}}},
	}
}

// ---- place ----

func (s *Server) runPlace(player string, args []string) reply {
	sender := s.findSessionByName(player)
	if len(args) == 0 {
		return errTokenEnd("command.unknown.command", 0)
	}
	switch args[0] {
	case "feature":
		if len(args) < 2 {
			return errTokenEnd("command.unknown.command", 2)
		}
		name := normalizeID(args[1])
		short := strings.TrimPrefix(name, "minecraft:")
		if !featureNames[short] {
			return componentReply(commandError("commands.place.feature.invalid", name))
		}
		var pos world.Pos
		if len(args) > 2 {
			bp, rep := s.parseBlockPosCommand(player, sender, args[2:], 3)
			if rep != nil {
				return *rep
			}
			if len(args) > 5 {
				return errToken("command.unknown.argument", 6)
			}
			pos = world.Pos{X: bp[0], Y: bp[1], Z: bp[2]}
		} else {
			x, y, z, _, _, _ := sender.Pos()
			pos = world.Pos{X: int(x), Y: int(y), Z: int(z)}
		}
		d := s.dims[sender.dimName()]
		if !s.placeFeatureName(d, short, pos) {
			return componentReply(commandError("commands.place.feature.failed"))
		}
		return opsEchoReply(translatable("commands.place.feature.success",
			nestedCompound{key: "", value: name},
			nestedCompound{key: "", value: int32(pos.X)},
			nestedCompound{key: "", value: int32(pos.Y)},
			nestedCompound{key: "", value: int32(pos.Z)}))
	case "template":
		if len(args) < 2 {
			return errTokenEnd("command.unknown.command", 2)
		}
		name := normalizeID(args[1])
		return componentReply(commandError("commands.place.template.invalid", name))
	case "jigsaw":
		if len(args) < 4 {
			return errTokenEnd("command.unknown.command", len(args)+1)
		}
		pool := normalizeID(args[1])
		short := strings.TrimPrefix(pool, "minecraft:")
		if !templatePoolNames[short] {
			return componentReply(commandError("commands.place.jigsaw.invalid", pool))
		}
		return componentReply(commandError("commands.place.jigsaw.failed"))
	case "structure":
		return s.runPlaceStructure(player, args[1:])
	}
	return errToken("command.unknown.argument", 1)
}
