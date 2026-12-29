package server

import (
	"slices"
	"strings"

	"mc-go/internal/world"
)

// The event indexes contain immutable definitions, never per-player
// progress. Build them after resolving pack overrides.
type advancementEvents struct {
	place          map[string][]advancementListener
	use            map[string][]advancementUseListener
	biome          map[string][]advancementListener
	contextual     []advancementLocationListener
	liveContextual []advancementLocationListener
	indexed        bool
}
type advancementListener struct {
	meta *advMeta
	crit string
}
type advancementUseListener struct {
	advancementListener
	tools map[string]bool
}
type advancementLocationListener struct {
	advancementListener
	accepts advancementPlayerPredicate
}

var builtinAdvancementEvents *advancementEvents

func init() {
	builtinAdvancementEvents = indexAdvancementEvents(gameAdvs)
}

func (s *Server) advEvents() *advancementEvents {
	if s == nil || s.advancementPack == nil {
		return builtinAdvancementEvents
	}
	if events := s.advancementPack.events; events != nil {
		return events
	}
	// Small programmatic registries may provide just the raw entries.
	return indexAdvancementEvents(s.advancementPack.entries)
}

func indexAdvancementEvents(definitions map[string]*advMeta) *advancementEvents {
	events := &advancementEvents{
		place:   map[string][]advancementListener{},
		use:     map[string][]advancementUseListener{},
		biome:   map[string][]advancementListener{},
		indexed: true,
	}
	ids := make([]string, 0, len(definitions))
	for id := range definitions {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for _, id := range ids {
		m := definitions[id]
		if m == nil {
			continue
		}
		for _, c := range m.placed {
			if !c.impossible {
				events.place[c.block] = append(events.place[c.block], advancementListener{m, c.crit})
			}
		}
		for _, c := range m.usedOn {
			if c.impossible {
				continue
			}
			for block, ok := range c.blocks {
				if ok {
					events.use[block] = append(events.use[block], advancementUseListener{advancementListener{m, c.crit}, c.toolItems})
				}
			}
		}
		for _, c := range m.locs {
			listener := advancementListener{m, c.crit}
			compiled, err := compileAdvancementTickPredicateChecked(c.conditions)
			if err != nil {
				continue
			}
			if names, ok := locationBiomeKeys(c.conditions); ok {
				for name := range names {
					events.biome[name] = append(events.biome[name], listener)
				}
			} else {
				entry := advancementLocationListener{listener, compiled.fn}
				events.contextual = append(events.contextual, entry)
				if !compiled.neverTrue() {
					events.liveContextual = append(events.liveContextual, entry)
				}
			}
		}
	}
	return events
}

// One literal biome or list of alternatives can share a single live
// biome lookup. Several entity conditions form a conjunction. Never
// flatten those lists, tags, other actors or additional requirements.
func locationBiomeKeys(raw any) (map[string]bool, bool) {
	conditions, _ := raw.(map[string]any)
	player := conditions["player"]
	if terms, ok := player.([]any); ok {
		if len(terms) != 1 {
			return nil, false
		}
		term, _ := terms[0].(map[string]any)
		if term["condition"] != "minecraft:entity_properties" || term["entity"] != "this" || len(term) != 3 {
			return nil, false
		}
		player = term["predicate"]
	}
	object, _ := player.(map[string]any)
	location, _ := object["minecraft:location"].(map[string]any)
	if len(conditions) != 1 || len(object) != 1 || len(location) != 1 {
		return nil, false
	}
	values, ok := location["biomes"].([]any)
	if !ok {
		values = []any{location["biomes"]}
	}
	names := make(map[string]bool, len(values))
	for _, v := range values {
		name, ok := v.(string)
		if !ok || name == "" || strings.HasPrefix(name, "#") {
			return nil, false
		}
		names[normalizeID(name)] = true
	}
	return names, true
}

func (c advancementListener) listeningLocked(sess *Session) bool {
	_, obtained := sess.advCrits[c.meta.id][c.crit]
	return !obtained && !sess.advDone[c.meta.id]
}

// A revocation reactivates the listener. Completed listeners must not
// consume randomness or do contextual work until reactivated.
func (c advancementListener) listening(sess *Session) bool {
	sess.advMu.Lock()
	defer sess.advMu.Unlock()
	return c.listeningLocked(sess)
}

// The connection's 20-tick location interval advances during freeze.
// Evaluate all conditions before any reward can change the next check.
func (s *Server) fireLocation(sess *Session) {
	events := s.advEvents()
	var biomeListeners []advancementListener
	if d := sess.dimension(); d != nil && len(events.biome) != 0 {
		x, y, z, _, _, _ := sess.Pos()
		key := s.spawnBiomeAt(d, world.Pos{X: floor(x), Y: floor(y), Z: floor(z)})
		biomeListeners = events.biome[normalizeID(key)]
	}
	contextual := events.contextual
	if events.indexed {
		contextual = events.liveContextual
	}
	if len(biomeListeners) == 0 && len(contextual) == 0 {
		return
	}
	var small [8]advancementListener
	pending := small[:0]
	var smallCtx [8]advancementLocationListener
	activeCtx := smallCtx[:0]
	sess.advMu.Lock()
	for _, c := range biomeListeners {
		if c.listeningLocked(sess) {
			pending = append(pending, c)
		}
	}
	for _, c := range contextual {
		if c.listeningLocked(sess) {
			activeCtx = append(activeCtx, c)
		}
	}
	sess.advMu.Unlock()
	for _, c := range activeCtx {
		if c.accepts(s, sess) == advancementPredicateTrue {
			pending = append(pending, c.advancementListener)
		}
	}
	for _, c := range pending {
		sess.grantGameCriterion(c.meta, c.crit)
	}
}
