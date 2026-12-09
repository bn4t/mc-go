package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"mc-go/internal/world"
)

// The other two vanilla player stores: players/stats/<uuid>.json and
// players/advancements/<uuid>.json. The stats file groups counters by
// stat_type registry name; the advancements file records each
// criterion's obtain timestamp as "2006-01-02 15:04:05 -0700" and ends
// with DataVersion — both shapes measured on a 26.2 save.

// statFileName maps a statKey to the file's "type:value" pair, the
// same registry names statNameHash feeds the hash function.
func statFileName(k statKey) (cat, val string, ok bool) {
	if k.category < 0 || int(k.category) >= len(statTypeNames) {
		return "", "", false
	}
	var vname string
	switch k.category {
	case statMined:
		vname, ok = blockIDName(k.id)
	case statCrafted, statUsed, statBroken, statPickedUp, statDropped:
		vname, ok = world.ItemName(k.id)
	case statKilled, statKilledBy:
		vname, ok = EntityTypeName(k.id)
	case statCustom:
		vname, ok = customStatName(k.id)
	}
	if !ok {
		return "", "", false
	}
	return statTypeNames[k.category], vname, true
}

// statFileKey resolves a "category:name"/"name" pair back to a
// statKey.
func statFileKey(catName, valName string) (statKey, bool) {
	catName = strings.TrimPrefix(catName, "minecraft:")
	valName = strings.TrimPrefix(valName, "minecraft:")
	cat := int32(slices.Index(statTypeNames[:], catName))
	var id int32
	var ok bool
	switch cat {
	case statMined:
		id, ok = BlockID(valName)
	case statCrafted, statUsed, statBroken, statPickedUp, statDropped:
		id, ok = world.ItemID(valName)
	case statKilled, statKilledBy:
		id, ok = EntityTypeID(valName)
	case statCustom:
		id, ok = CustomStatID(valName)
	default:
		return statKey{}, false
	}
	return statKey{cat, id}, ok
}

// statsFileJSON renders the stats file in vanilla's layout. Entries
// follow StatsOrder, which preserves what a load read off the file —
// vanilla iterates its table when writing, so a reload replays the
// file's own sequence rather than an alphabetical one.
func statsFileJSON(p playerPersist) []byte {
	var b strings.Builder
	b.WriteString(`{"stats":{`)
	seen := map[string]bool{}
	cats := map[string][]string{}
	for _, key := range p.StatsOrder {
		k, ok := parseStatPersistKey(key)
		if !ok {
			continue
		}
		cat, val, ok := statFileName(k)
		if !ok {
			continue
		}
		cats[cat] = append(cats[cat], val)
		seen[key] = true
	}
	// Entries whose order was not recorded (hand-written data files)
	// append at the end of their category in sorted order.
	extra := map[string][]string{}
	for key := range p.Stats {
		if seen[key] {
			continue
		}
		k, ok := parseStatPersistKey(key)
		if !ok {
			continue
		}
		if cat, val, ok := statFileName(k); ok {
			extra[cat] = append(extra[cat], val)
		}
	}
	firstCat := true
	for cat, values := range extra {
		sort.Strings(values)
		cats[cat] = append(cats[cat], values...)
	}
	// Category order is the order StatsOrder first mentioned them in;
	// categories only reachable through Stats' extras sort after.
	catOrder := []string{}
	wroteCat := map[string]bool{}
	for _, key := range p.StatsOrder {
		k, _ := parseStatPersistKey(key)
		cat, _, ok := statFileName(k)
		if ok && !wroteCat[cat] {
			wroteCat[cat] = true
			catOrder = append(catOrder, cat)
		}
	}
	rest := []string{}
	for cat := range cats {
		if !wroteCat[cat] {
			rest = append(rest, cat)
		}
	}
	sort.Strings(rest)
	catOrder = append(catOrder, rest...)
	for _, cat := range catOrder {
		if !firstCat {
			b.WriteByte(',')
		}
		firstCat = false
		fmt.Fprintf(&b, "%q:{", "minecraft:"+cat)
		for i, val := range cats[cat] {
			if i > 0 {
				b.WriteByte(',')
			}
			k, _ := statFileKey(cat, val)
			fmt.Fprintf(&b, "%q:%d", "minecraft:"+val, p.Stats[statPersistKey(k)])
		}
		b.WriteByte('}')
	}
	fmt.Fprintf(&b, `},"DataVersion":%d}`, world.DataVersion26_2)
	return []byte(b.String())
}

// advTimeFmt is the criterion timestamp a vanilla advancements file
// uses: local-time zone offset, space separated.
const advTimeFmt = "2006-01-02 15:04:05 -0700"

// advancementsFileJSON renders the advancements file. Advancement ids
// sort — the persisted record is a map, so no earlier order survives;
// vanilla's own order is hash-map iteration anyway.
func advancementsFileJSON(p playerPersist) []byte {
	var b strings.Builder
	b.WriteByte('{')
	ids := make([]string, 0, len(p.Advancements))
	for id := range p.Advancements {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	first := true
	for _, id := range ids {
		if !first {
			b.WriteByte(',')
		}
		first = false
		name := id
		if !strings.Contains(name, ":") {
			name = "minecraft:" + name
		}
		a := p.Advancements[id]
		fmt.Fprintf(&b, "%q:{\"criteria\":{", name)
		crits := make([]string, 0, len(a.Criteria))
		for c := range a.Criteria {
			crits = append(crits, c)
		}
		sort.Strings(crits)
		for j, c := range crits {
			if j > 0 {
				b.WriteByte(',')
			}
			fmt.Fprintf(&b, "%q:%q", c, time.UnixMilli(a.Criteria[c]).Format(advTimeFmt))
		}
		fmt.Fprintf(&b, `},"done":%v}`, a.Done)
	}
	fmt.Fprintf(&b, `,"DataVersion":%d}`, world.DataVersion26_2)
	return []byte(b.String())
}

// readStatsFile validates the entire document before loading any counters.
// Within a valid document, an unreadable category or counter is skipped.
// Valid counters retain the file's order in StatsOrder.
func readStatsFile(raw []byte, p *playerPersist) {
	var root map[string]json.RawMessage
	if err := json.Unmarshal(raw, &root); err != nil {
		return
	}
	categoryOrder, categories := orderedStatFields(root["stats"])
	for _, catName := range categoryOrder {
		statOrder, counters := orderedStatFields(categories[catName])
		for _, statName := range statOrder {
			var n *float64
			if err := json.Unmarshal(counters[statName], &n); err != nil || n == nil {
				continue
			}
			k, ok := statFileKey(catName, statName)
			if !ok {
				continue
			}
			pk := statPersistKey(k)
			if p.Stats == nil {
				p.Stats = map[string]int32{}
			}
			if _, exists := p.Stats[pk]; !exists {
				p.StatsOrder = append(p.StatsOrder, pk)
			}
			p.Stats[pk] = int32(*n)
		}
	}
}

// orderedStatFields keeps the first position and the last value of a JSON key.
func orderedStatFields(raw json.RawMessage) ([]string, map[string]json.RawMessage) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	if open, err := dec.Token(); err != nil || open != json.Delim('{') {
		return nil, nil
	}
	var order []string
	fields := map[string]json.RawMessage{}
	for dec.More() {
		token, err := dec.Token()
		if err != nil {
			return nil, nil
		}
		key, _ := token.(string)
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return nil, nil
		}
		if _, exists := fields[key]; !exists {
			order = append(order, key)
		}
		fields[key] = value
	}
	return order, fields
}

// readAdvancementsFile loads progress only after the entire document decodes.
// Login reconciles the stored criteria with the active definitions.
func readAdvancementsFile(raw []byte, p *playerPersist) {
	var f map[string]json.RawMessage
	if json.Unmarshal(raw, &f) != nil || f == nil {
		return
	}
	progress := make(map[string]savedAdv, len(f))
	for name, body := range f {
		if name == "DataVersion" {
			continue
		}
		id, err := advancementReferenceID(name)
		if err != nil {
			return
		}
		if _, exists := progress[id]; exists {
			return
		}
		var entry *struct {
			Criteria map[string]string `json:"criteria"`
			Done     bool              `json:"done"`
		}
		if json.Unmarshal(body, &entry) != nil || entry == nil {
			return
		}
		a := savedAdv{Done: entry.Done}
		for c, ts := range entry.Criteria {
			t, err := time.Parse(advTimeFmt, ts)
			if err != nil {
				return
			}
			if a.Criteria == nil {
				a.Criteria = map[string]int64{}
			}
			a.Criteria[c] = t.UnixMilli()
		}
		progress[id] = a
	}
	for id, a := range progress {
		if len(a.Criteria) == 0 && !a.Done {
			delete(progress, id)
		}
	}
	p.Advancements = progress
	p.nativeAdvancementProgress = true
}

// savePlayerMetaFile writes the stats and advancements files for one
// persist — vanilla touches all three player files together on
// disconnect and on save-all.
func (s *Server) savePlayerMetaFile(p playerPersist) error {
	s.waitNativeWorldSaveOwned()
	return writeNativePlayerMetaFile(s.WorldDir, p)
}

func writeNativePlayerMetaFile(worldDir string, p playerPersist) error {
	if worldDir == "" || p.UUID == ([16]byte{}) {
		return nil
	}
	dash := DashUUID(p.UUID)
	dirs := []string{
		filepath.Join(worldDir, "players", "stats"),
		filepath.Join(worldDir, "players", "advancements"),
	}
	for _, d := range dirs {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return err
		}
	}
	if err := os.WriteFile(filepath.Join(dirs[0], dash+".json"), statsFileJSON(p), 0o644); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dirs[1], dash+".json"), advancementsFileJSON(p), 0o644)
}

// savePlayerMetaFiles writes the stats and advancements files for
// every collected persist — the same set savePlayerFiles writes.
func (s *Server) savePlayerMetaFiles(persists map[[16]byte]playerPersist) {
	for u, p := range persists {
		if u == ([16]byte{}) {
			continue
		}
		if err := s.savePlayerMetaFile(p); err != nil && s.dataSaveErr == nil {
			s.dataSaveErr = err
		}
	}
}

// loadPlayerMetaFiles reads the stats and advancements companions of a
// uuid's .dat into the same saved-player entry.
func (s *Server) loadPlayerMetaFiles() {
	s.savedPlayersMu.Lock()
	defer s.savedPlayersMu.Unlock()
	for key, p := range s.savedPlayers {
		if p.UUID == ([16]byte{}) {
			continue
		}
		s.readNativePlayerMetaFiles(&p)
		s.savedPlayers[key] = p
	}
}

func (s *Server) readNativePlayerMetaFiles(p *playerPersist) {
	dir := filepath.Join(s.WorldDir, "players")
	name := DashUUID(p.UUID) + ".json"
	if raw, err := os.ReadFile(filepath.Join(dir, "stats", name)); err == nil {
		readStatsFile(raw, p)
	}
	if raw, err := os.ReadFile(filepath.Join(dir, "advancements", name)); err == nil {
		readAdvancementsFile(raw, p)
	}
}
