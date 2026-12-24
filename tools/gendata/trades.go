package main

import (
	"archive/zip"
	"fmt"
	"log"
	"maps"
	"slices"
	"strings"
)

// Offers draw an index from the remaining tag members. Flatten nested
// tags in declaration order, including only the first occurrence of
// each recipe. Sorting members here would change seeded results.
func genTradeSets(zr *zip.Reader) []byte {
	definitions := readJSON(zr, "villager_trade")
	sets := readJSON(zr, "trade_set")
	tags := map[string][]string{}
	for id, raw := range readJSON(zr, "tags/villager_trade") {
		for _, v := range asList(asMap(raw)["values"]) {
			entry := asString(v)
			if entry == "" {
				log.Fatalf("unsupported trade tag entry %s: %v", id, v)
			}
			tags[id] = append(tags[id], entry)
		}
	}
	expanded, err := orderedTags(tags)
	if err != nil {
		log.Fatal(err)
	}
	var b strings.Builder
	writeHeader(&b, "tools/gendata")
	b.WriteString("package data\n\n")
	b.WriteString("// TradeSet identifies the random sequence, number of draws and ordered\n// candidate keys in VillagerTrades for one profession level or trader pool.\n")
	b.WriteString("type TradeSet struct { Sequence string; Amount int; Trades []string }\n\n")
	b.WriteString("// TradeSets contains the built-in merchant pools by data pack path.\nvar TradeSets = map[string]TradeSet{\n")
	for _, key := range slices.Sorted(maps.Keys(sets)) {
		spec := asMap(sets[key])
		seq, tag := asString(spec["random_sequence"]), asString(spec["trades"])
		n, ok := spec["amount"].(float64)
		if len(spec) != 3 || !ok || n != float64(int(n)) || n <= 0 || seq == "" || !strings.HasPrefix(tag, "#") {
			log.Fatalf("unsupported trade set %s: %v", key, spec)
		}
		members := expanded[name(tag[1:])]
		if len(members) == 0 {
			log.Fatalf("empty trade set %s: %s", key, tag)
		}
		fmt.Fprintf(&b, "%q:{Sequence:%q,Amount:%d,Trades:[]string{\n", key, seq, int(n))
		for _, member := range members {
			if _, ok := definitions[member]; !ok {
				log.Fatalf("missing trade %s in %s", member, tag)
			}
			fmt.Fprintf(&b, "%q,\n", member)
		}
		b.WriteString("}},\n")
	}
	b.WriteString("}\n")
	return []byte(b.String())
}
