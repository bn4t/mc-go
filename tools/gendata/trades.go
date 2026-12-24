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
// each entry. Sorting members here would change seeded results.
func orderedTradeTags(zr *zip.Reader, kind string) map[string][]string {
	tags := map[string][]string{}
	for id, raw := range readJSON(zr, "tags/"+kind) {
		for _, v := range asList(asMap(raw)["values"]) {
			entry := asString(v)
			if entry == "" {
				log.Fatalf("unsupported %s tag entry %s: %v", kind, id, v)
			}
			tags[id] = append(tags[id], entry)
		}
	}
	expanded, err := orderedTags(tags)
	if err != nil {
		log.Fatal(err)
	}
	return expanded
}

func genTradeSets(zr *zip.Reader) []byte {
	definitions := readJSON(zr, "villager_trade")
	sets := readJSON(zr, "trade_set")
	expanded := orderedTradeTags(zr, "villager_trade")
	potions := orderedTradeTags(zr, "potion")
	enchants := orderedTradeTags(zr, "enchantment")
	if len(enchants["on_traded_equipment"]) == 0 || !slices.Equal(enchants["on_traded_equipment"], enchants["in_enchanting_table"]) {
		log.Fatal("traded equipment requires a separate enchantment order")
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
	for _, opt := range []struct {
		key string
		ids []string
	}{
		{"TradeablePotions", potions["tradeable"]},
		{"TradeableEnchantments", enchants["tradeable"]},
		{"DoubleTradePriceEnchantments", enchants["double_trade_price"]},
	} {
		if len(opt.ids) == 0 {
			log.Fatalf("empty trade options for %s", opt.key)
		}
		fmt.Fprintf(&b, "\n// %s lists the built-in tag members in declaration order.\nvar %s = []string{\n", opt.key, opt.key)
		for _, id := range opt.ids {
			fmt.Fprintf(&b, "%q,\n", id)
		}
		b.WriteString("}\n")
	}
	return []byte(b.String())
}
