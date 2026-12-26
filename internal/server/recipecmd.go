package server

import (
	"strings"

	"mc-go/internal/data"
	"mc-go/internal/protocol"
)

// A command reports the requested recipe count and the selected players,
// while the numeric result counts displays that actually changed. A single
// map cloning grant, for example, can contribute eight per player.
func (s *Server) runRecipe(player string, args []string) reply {
	if len(args) == 0 {
		return errTokenEnd("command.unknown.command", 0)
	}
	give := args[0] == "give"
	if !give && args[0] != "take" {
		return errToken("command.unknown.argument", 1)
	}
	if len(args) < 2 {
		return errTokenEnd("command.unknown.command", len(args))
	}
	// A malformed target fails during parsing. An empty match fails
	// only once the complete command, including the key, has parsed.
	targets, bad := s.namedPlayerTargets(player, args[1], 2)
	if bad != nil && bad.fail != nil {
		return *bad
	}
	if len(args) < 3 {
		return errTokenEnd("command.unknown.command", len(args))
	}
	all := args[2] == "*"
	var key string
	if !all {
		end := reslocRead(args[2])
		var ok bool
		key, ok = reslocID(args[2][:end])
		if !ok {
			return errToken("argument.id.invalid", 3)
		}
		if end < len(args[2]) {
			return errTokenOff("command.expected.separator", 3, end)
		}
		if strings.HasPrefix(key, ":") {
			key = "minecraft" + key
		}
	}
	if len(args) > 3 {
		return errToken("command.unknown.argument", 4)
	}
	if bad != nil {
		return *bad
	}
	start, end := 0, len(data.Recipes)
	if !all {
		idx, ok := recipeIndex[strings.TrimPrefix(key, "minecraft:")]
		if !ok {
			return componentReply(commandError("recipe.notFound", key))
		}
		start, end = idx, idx+1
	}
	changed := 0
	for _, sess := range targets {
		changed += changeRecipeBook(sess, give, start, end)
	}
	if changed == 0 {
		return recipeFailure(give)
	}
	count := int32(end - start)
	if all && targets[0].ver.Protocol == 775 {
		count = java775RecipeCount
	}
	prefix := "commands.recipe." + args[0] + ".success."
	var msg component
	if len(targets) == 1 {
		msg = translatable(prefix+"single", nestedCompound{key: "", value: count}, s.entityTargetComponent(targets[0]))
	} else {
		msg = translatable(prefix+"multiple", count, int32(len(targets)))
	}
	r := opsEchoReply(msg)
	r.result, r.hasResult = changed, true
	return r
}

// recipeIndex maps recipe names to their data.Recipes index.
var recipeIndex = func() map[string]int {
	m := make(map[string]int, len(data.Recipes))
	for i, r := range data.Recipes {
		m[r.ID] = i
	}
	return m
}()

// Emit one private delta per changed book, preserving display order.
// Some special recipes have no book entries. The legacy protocol can
// also omit a recipe from the canonical catalogue.
func changeRecipeBook(sess *Session, give bool, start, end int) int {
	var entries protocol.Buffer
	changed := 0
	for i := start; i < end; i++ {
		r := data.Recipes[i]
		if !recipeBookable(r) {
			continue
		}
		ids := recipeDisplayIDsForSession(sess, i)
		if len(ids) == 0 {
			continue
		}
		if give {
			if !sess.unlockRecipe(i) {
				continue
			}
			sess.grantRecipeCriterion(i)
			changed += recipeEntryForSession(sess, &entries, i, recipeGiveFlags(r))
		} else if sess.lockRecipe(i) {
			for _, id := range ids {
				entries.VarInt(id)
			}
			changed += len(ids)
		}
	}
	if changed == 0 {
		return 0
	}
	var packet protocol.Buffer
	packet.VarInt(int32(changed))
	packet.Raw(entries.Bytes())
	if give {
		packet.Bool(false)
		sess.write(sess.ids().PlayRecipeBookAdd, packet.Bytes())
	} else {
		sess.write(IDPlayRecipeBookRemove, packet.Bytes())
	}
	return changed
}

func recipeFailKey(give bool) string {
	if give {
		return "commands.recipe.give.failed"
	}
	return "commands.recipe.take.failed"
}

// markRecipesUnlocked records recipe names as known without emitting
// packets; used when the join-time unlock blob goes out.
func (sess *Session) markRecipesUnlocked(names ...string) {
	sess.recipesMu.Lock()
	defer sess.recipesMu.Unlock()
	if sess.unlockedRecipes == nil {
		sess.unlockedRecipes = map[int]bool{}
	}
	for _, n := range names {
		if idx, ok := recipeIndex[n]; ok {
			sess.unlockedRecipes[idx] = true
		}
	}
}

// unlockRecipe adds a recipe to the book; it reports false when the
// recipe was already known.
func (sess *Session) unlockRecipe(idx int) bool {
	sess.recipesMu.Lock()
	defer sess.recipesMu.Unlock()
	if sess.unlockedRecipes == nil {
		sess.unlockedRecipes = map[int]bool{}
	}
	if sess.unlockedRecipes[idx] {
		return false
	}
	sess.unlockedRecipes[idx] = true
	return true
}

// lockRecipe removes a recipe from the book; it reports false when the
// recipe was not known.
func (sess *Session) lockRecipe(idx int) bool {
	sess.recipesMu.Lock()
	defer sess.recipesMu.Unlock()
	if !sess.unlockedRecipes[idx] {
		return false
	}
	delete(sess.unlockedRecipes, idx)
	if sess.ver.Protocol == ProtocolVersion {
		delete(sess.seenRecipes, int32(idx))
	}
	return true
}

func recipeFailure(give bool) reply {
	r := componentReply(commandError(recipeFailKey(give)))
	r.result, r.hasResult = 0, true
	return r
}
