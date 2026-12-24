//go:build blackbox

package blackbox

import (
	"bytes"
	"fmt"
	"strconv"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// The item bytes and saved counts below come from seeded interactions
// with the official server. Keep them independent of the recipe tables.
type seededMarket struct {
	job, region string
	level       int32
	seed, next  int32
	offers      []merchantExample
}

func stockItem(id string, n int32) map[string]any {
	return map[string]any{"id": "minecraft:" + id, "count": n}
}
func stockOffer(items, buy string, count int32, sell string, qty, uses, xp int32, discount float32) merchantExample {
	fields := map[string]any{"buy": stockItem(buy, count), "sell": stockItem(sell, qty), "priceMultiplier": discount}
	if uses != 4 {
		fields["maxUses"] = uses
	}
	if xp != 1 {
		fields["xp"] = xp
	}
	return merchantExample{items: items, saved: fields}
}
func stockSecond(offer merchantExample, name string, n int32) merchantExample {
	offer.saved["buyB"] = stockItem(name, n)
	return offer
}
func stockPatch(offer merchantExample, field, key string, value any) merchantExample {
	offer.saved[field].(map[string]any)["components"] = map[string]any{"minecraft:" + key: value}
	return offer
}

// The same seed on separate JVMs reversed pairs in the enchantment
// map, including protection and feather falling on the same boots.
// Compare only these maps without regard to iteration order. Header,
// offer order, component ids, costs, tail fields and every other byte
// still have to match the recorded body.
func sameSeededOffers(t *testing.T, got, want []byte, recipes []merchantExample) bool {
	t.Helper()
	if bytes.Equal(got, want) {
		return true
	}
	if len(got) != len(want) {
		return false
	}
	reader := protocol.NewPacketReader(want)
	_, err := reader.VarInt()
	count, errCount := reader.VarInt()
	if err != nil || errCount != nil || int(count) != len(recipes) {
		t.Fatal("invalid offer fixture header")
	}
	offset := len(want) - reader.Remaining()
	normalized := bytes.Clone(got)
	for _, r := range recipes {
		end := offset + len(r.items)/2
		offset = end + 25 // stock flag and six four-byte fields
		sell, _ := r.saved["sell"].(map[string]any)
		components, _ := sell["components"].(map[string]any)
		levels, _ := components["minecraft:enchantments"].(map[string]any)
		if len(levels) < 2 {
			continue
		}
		// These equipment fixtures end in the enchantment map followed
		// by the absent second payment. Each id and level fits one byte.
		first := end - 1 - 2*len(levels)
		if first < 2 || end > len(want) || want[end-1] != 0 || want[first-2] != 13 || int(want[first-1]) != len(levels) {
			t.Fatal("unexpected gear fixture layout")
		}
		pending := make(map[byte]byte, len(levels))
		for i := first; i < end-1; i += 2 {
			id, level := want[i], want[i+1]
			if _, dupe := pending[id]; dupe || id >= 128 || level >= 128 {
				t.Fatal("unexpected enchantment fixture")
			}
			pending[id] = level
		}
		for i := first; i < end-1; i += 2 {
			level, ok := pending[got[i]]
			if !ok || got[i+1] != level {
				return false
			}
			delete(pending, got[i])
		}
		copy(normalized[first:end-1], want[first:end-1])
	}
	return bytes.Equal(normalized, want)
}

func TestSeededOfferWireComparison(t *testing.T) {
	gear := stockPatch(stockOffer("9f07180001e80701000d0228011b0200", "emerald", 24, "diamond_leggings", 1, 3, 15, .2), "sell", "enchantments", map[string]any{"minecraft:unbreaking": int32(1), "minecraft:projectile_protection": int32(2)})
	f := merchantFixture{kind: "villager", level: 4, recipes: []merchantExample{gear}}
	raw := f.wire(t, 1)
	reordered := bytes.Clone(raw)
	copy(reordered[13:17], []byte{27, 2, 40, 1})
	if !sameSeededOffers(t, reordered, raw, f.recipes) {
		t.Fatal("reordered map rejected")
	}
	for _, tc := range []struct {
		pos   int
		value byte
	}{{4, 23}, {12, 1}, {13, 40}, {14, 1}, {16, 2}, {17, 1}, {len(raw) - 1, 0}} {
		edited := bytes.Clone(reordered)
		edited[tc.pos] = tc.value
		if sameSeededOffers(t, edited, raw, f.recipes) {
			t.Errorf("accepted change at %d", tc.pos)
		}
	}
	duplicate := bytes.Clone(reordered)
	copy(duplicate[13:15], duplicate[15:17])
	if sameSeededOffers(t, duplicate, raw, f.recipes) || sameSeededOffers(t, reordered[:len(raw)-1], raw, f.recipes) {
		t.Error("accepted duplicate enchantment or truncated packet")
	}
}

func checkSeededMarkets(t *testing.T, name string, cases []seededMarket) {
	t.Helper()
	runMobAirProbe(t, name, func(view *mobAirProbe) {
		p := view.entityReachProbe
		t := p.t
		p.command("gamemode survival")
		p.command("gamerule minecraft:spawn_mobs false")
		enableInventoryClock(p)
		var win int32
		for i, tc := range cases {
			t.Log(tc.job, tc.region, tc.level, tc.seed)
			f := merchantFixture{kind: "villager", profession: tc.job, region: tc.region, level: tc.level, finalized: true, recipes: tc.offers}
			id := fmt.Sprintf("minecraft:trade_set/%s/level_%d", tc.job, tc.level)
			extra := fmt.Sprintf(`VillagerData:{profession:%q,level:%d,type:%q}`, tc.job, tc.level, tc.region)
			if tc.job == "wandering_trader" {
				f.kind = tc.job
				id = "minecraft:trade_set/wandering_trader/buying"
				extra = "DespawnDelay:2000"
			}
			movingBorderReply(t, p.command(fmt.Sprintf("random reset * %d false false", tc.seed)), "commands.random.reset.all.success")
			tag := "market" + strconv.Itoa(i)
			cmd := fmt.Sprintf("summon %s 10.5 -60 .5 {Tags:[%q],NoAI:1b,Silent:1b,NoGravity:1b,PersistenceRequired:1b,%s}", f.kind, tag, extra)
			if err := p.client.Command(cmd); err != nil {
				t.Fatal(err)
			}
			merchant := waitEntityAtBB(t, p.client, f.kind, 10.5, -60, .5)
			if _, present := p.query(merchant, nil)["Offers"]; present {
				t.Fatal("early stock initialization")
			}
			for hand := int32(1); hand >= 0; hand-- {
				win++
				packets := merchantPackets(p, func() { askMerchant(p, merchant, hand) })
				if len(packets) != 3 || packets[0].ID != server.IDPlayOpenScreen || packets[1].ID != server.IDPlayContainerContent || packets[2].ID != server.IDPlayMerchantOffers || !sameSeededOffers(t, packets[2].Data, f.wire(t, win), f.recipes) {
					t.Fatalf("window %d packets %+v, want offers %x", win, packets, f.wire(t, win))
				}
				f.check(t, p.query(merchant, nil), false)
				sendChatWirePacket(t, p.client, server.IDPlayCloseContainerSB, []byte{byte(win)})
				f.check(t, p.query(merchant, nil), true)
			}
			// The next draw distinguishes consuming too many values, rolling
			// again on a reopen and bypassing the saved sequence entirely.
			checkRandomSequenceCommand(t, p.client, "random value 0..999999 "+id, "commands.random.sample.success", tc.next)
			p.command("tp @e[tag=" + tag + ",limit=1] 70.5 -60 30.5")
		}
	})
}

// The first server saves a villager without stock and a named
// sequence. Go generates the offers and the returning vanilla server
// must see both the stock and the advanced random stream.
func TestGeneratedMerchantNativeHandoff(t *testing.T) {
	const seq = "minecraft:trade_set/farmer/level_1"
	h := mobHandoff{name: "ColdStock", kind: "villager", tag: "cold_stock"}
	f := merchantFixture{kind: h.kind, profession: "farmer", region: "plains", level: 1, finalized: true}
	h.create = func(p *entityReachProbe) int32 {
		movingBorderReply(t, p.command("random reset "+seq+" 12345 false false"), "commands.random.reset.success")
		// Exercise the save path through an unrelated stream. Leave the
		// farmer's sequence at its initial position for the cold load.
		movingBorderReply(t, p.command("random value 0..999999 test:market_witness"), "commands.random.sample.success")
		if err := p.client.Command(`summon villager 8.5 -60 9.5 {Tags:["cold_stock"],NoAI:1b,NoGravity:1b,Silent:1b,PersistenceRequired:1b,VillagerData:{profession:"farmer",level:1}}`); err != nil {
			t.Fatal(err)
		}
		return waitEntityAtBB(t, p.client, h.kind, 8.5, -60, 9.5)
	}
	h.check = func(d map[string]any) {
		if f.recipes == nil {
			if _, present := d["Offers"]; present {
				t.Fatalf("early offers %#v", d["Offers"])
			}
			return
		}
		f.check(t, d, false)
	}
	h.resume = func(p *entityReachProbe, id int32, phase string) {
		h.check(p.query(id, nil))
		if phase == "Go" {
			var got []conformance.Packet
			askMerchant(p, id, 0)
			d := p.query(id, func(q conformance.Packet) {
				switch q.ID {
				case server.IDPlayOpenScreen, server.IDPlayContainerContent, server.IDPlayMerchantOffers, server.IDPlayContainerClose:
					got = append(got, q)
				}
			})
			f.recipes = []merchantExample{stockOffer("d4071400019f07000000", "wheat", 20, "emerald", 1, 16, 2, 0.05), stockOffer("9f07010006d507000000", "emerald", 1, "bread", 6, 16, 1, 0.05)}
			h.check(d)
			if len(got) != 3 || got[0].ID != server.IDPlayOpenScreen || got[1].ID != server.IDPlayContainerContent || got[2].ID != server.IDPlayMerchantOffers || !bytes.Equal(got[2].Data, f.wire(t, 1)) {
				t.Fatalf("cold stock %+v", got)
			}
			sendChatWirePacket(t, p.client, server.IDPlayCloseContainerSB, []byte{1})
			h.check(p.query(id, nil))
			return
		}
		f.open(p, id, 1, 0, false)
		checkRandomSequenceCommand(t, p.client, "random value 0..999999 "+seq, "commands.random.sample.success", int32(877093))
	}
	h.run(t)
}

func TestMerchantGenerationGuardsParity(t *testing.T) {
	runMobAirProbe(t, "NoMarket", func(view *mobAirProbe) {
		p := view.entityReachProbe
		t := p.t
		p.command("gamemode survival")
		p.command("gamerule minecraft:spawn_mobs false")
		enableInventoryClock(p)
		for i, tc := range []struct {
			job   string
			level int
			extra string
		}{
			{"farmer", 1, ",Offers:{}"}, {"farmer", 2, ",Offers:{Recipes:[]}"}, {"farmer", 1, ",Age:-200"}, {"farmer", 6, ""}, {"none", 1, ""}, {"nitwit", 1, ""},
		} {
			seq := fmt.Sprintf("minecraft:trade_set/%s/level_%d", tc.job, tc.level)
			movingBorderReply(t, p.command("random reset "+seq+" 17 false false"), "commands.random.reset.success")
			tag := fmt.Sprintf("empty%d", i)
			cmd := fmt.Sprintf(`summon villager 10.5 -60 .5 {Tags:[%q],NoAI:1b,Silent:1b,NoGravity:1b,VillagerData:{profession:%q,level:%d}%s}`, tag, tc.job, tc.level, tc.extra)
			if err := p.client.Command(cmd); err != nil {
				t.Fatal(err)
			}
			id := waitEntityAtBB(t, p.client, "villager", 10.5, -60, .5)
			if got := merchantPackets(p, func() { askMerchant(p, id, 0) }); len(got) != 0 {
				t.Fatalf("guard %d menu %+v", i, got)
			}
			if d := p.query(id, nil); i == 2 {
				if _, ok := d["Offers"]; ok {
					t.Fatalf("baby initialized offers %#v", d["Offers"])
				}
			} else if fields, ok := d["Offers"].(map[string]any); !ok || len(fields) != 0 {
				t.Fatalf("case %d offers %#v", i, d["Offers"])
			}
			checkRandomSequenceCommand(t, p.client, "random value 0..999999 "+seq, "commands.random.sample.success", int32(14165))
			p.command("tp @e[tag=" + tag + ",limit=1] 70.5 -60 30.5")
		}
	})
}

func TestFarmerOfferGenerationParity(t *testing.T) {
	checkSeededMarkets(t, "GrowMarket", seededFarmerMarkets())
}

func seededFarmerMarkets() []seededMarket {
	return []seededMarket{
		{"farmer", "plains", 1, 0, 152171, []merchantExample{
			stockOffer("9f07010006d507000000", "emerald", 1, "bread", 6, 16, 1, 0.05),
			stockOffer("d4071400019f07000000", "wheat", 20, "emerald", 1, 16, 2, 0.05),
		}},
		{"farmer", "plains", 1, 1, 192146, []merchantExample{
			stockOffer("e9091600019f07000000", "carrot", 22, "emerald", 1, 16, 2, 0.05),
			stockOffer("d4071400019f07000000", "wheat", 20, "emerald", 1, 16, 2, 0.05),
		}},
		{"farmer", "plains", 1, 17, 169076, []merchantExample{
			stockOffer("d4071400019f07000000", "wheat", 20, "emerald", 1, 16, 2, 0.05),
			stockOffer("e9091600019f07000000", "carrot", 22, "emerald", 1, 16, 2, 0.05),
		}},
		{"farmer", "plains", 1, -18, 541404, []merchantExample{
			stockOffer("9f07010006d507000000", "emerald", 1, "bread", 6, 16, 1, 0.05),
			stockOffer("ea091a00019f07000000", "potato", 26, "emerald", 1, 16, 2, 0.05),
		}},
		{"farmer", "plains", 1, 12345, 877093, []merchantExample{
			stockOffer("d4071400019f07000000", "wheat", 20, "emerald", 1, 16, 2, 0.05),
			stockOffer("9f07010006d507000000", "emerald", 1, "bread", 6, 16, 1, 0.05),
		}},
		{"farmer", "plains", 2, 12345, 877093, []merchantExample{
			stockOffer("80030600019f07000000", "pumpkin", 6, "emerald", 1, 12, 10, 0.05),
			stockOffer("9f070100049907000000", "emerald", 1, "apple", 4, 16, 5, 0.05),
		}},
		{"farmer", "plains", 3, 12345, 877093, []merchantExample{
			stockOffer("9f07030012eb08000000", "emerald", 3, "cookie", 18, 12, 10, 0.05),
			stockOffer("b5030400019f07000000", "melon", 4, "emerald", 1, 12, 20, 0.05),
		}},
		{"farmer", "plains", 4, 12345, 18404, []merchantExample{
			stockOffer("9f07030001da08000000", "emerald", 3, "cake", 1, 12, 15, 0.05),
			stockPatch(stockOffer("9f07010001db0a01003501160700", "emerald", 1, "suspicious_stew", 1, 12, 15, 0.05), "sell", "suspicious_stew_effects", nbt.List{Elem: nbt.TagCompound, Items: []any{map[string]any{"id": "minecraft:saturation", "duration": int32(7)}}}),
		}},
		{"farmer", "plains", 5, 12345, 877093, []merchantExample{
			stockOffer("9f07030003ee09000000", "emerald", 3, "golden_carrot", 3, 12, 30, 0.05),
			stockOffer("9f070400038609000000", "emerald", 4, "glistering_melon_slice", 3, 12, 30, 0.05),
		}},
	}
}

func TestMerchantProfessionPoolsParity(t *testing.T) {
	checkSeededMarkets(t, "LocalMarket", []seededMarket{
		{"butcher", "plains", 1, -456, 250326, []merchantExample{
			stockOffer("f3070700019f07000000", "porkchop", 7, "emerald", 1, 16, 2, 0.05),
			stockOffer("9f07010001810a000000", "emerald", 1, "rabbit_stew", 1, 12, 1, 0.05),
		}},
		{"butcher", "plains", 2, -456, 250326, []merchantExample{
			stockOffer("9f07010005f407000000", "emerald", 1, "cooked_porkchop", 5, 16, 5, 0.05),
			stockOffer("9f07010008f608000000", "emerald", 1, "cooked_chicken", 8, 16, 5, 0.05),
		}},
		{"butcher", "plains", 3, -456, 250326, []merchantExample{
			stockOffer("8e0a0700019f07000000", "mutton", 7, "emerald", 1, 16, 20, 0.05),
			stockOffer("f3080a00019f07000000", "beef", 10, "emerald", 1, 16, 20, 0.05),
		}},
		{"butcher", "plains", 4, -456, 743425, []merchantExample{
			stockOffer("a0080a00019f07000000", "dried_kelp_block", 10, "emerald", 1, 12, 30, 0.05),
		}},
		{"butcher", "plains", 5, -456, 743425, []merchantExample{
			stockOffer("fc0a0a00019f07000000", "sweet_berries", 10, "emerald", 1, 12, 30, 0.05),
		}},
		{"cleric", "plains", 1, -456, 250326, []merchantExample{
			stockOffer("f7082000019f07000000", "rotten_flesh", 32, "emerald", 1, 16, 2, 0.05),
			stockOffer("9f07010002e905000000", "emerald", 1, "redstone", 2, 12, 1, 0.05),
		}},
		{"cleric", "plains", 2, -456, 250326, []merchantExample{
			stockOffer("a8070300019f07000000", "gold_ingot", 3, "emerald", 1, 12, 10, 0.05),
			stockOffer("9f07010001a007000000", "emerald", 1, "lapis_lazuli", 1, 12, 5, 0.05),
		}},
		{"cleric", "plains", 3, -456, 250326, []merchantExample{
			stockOffer("820a0200019f07000000", "rabbit_foot", 2, "emerald", 1, 12, 20, 0.05),
			stockOffer("9f070400018b03000000", "emerald", 4, "glowstone", 1, 12, 10, 0.05),
		}},
		{"cleric", "plains", 4, -456, 250326, []merchantExample{
			stockOffer("fd080900019f07000000", "glass_bottle", 9, "emerald", 1, 12, 30, 0.05),
			stockOffer("9f07050001f808000000", "emerald", 5, "ender_pearl", 1, 12, 15, 0.05),
		}},
		{"cleric", "plains", 5, -456, 250326, []merchantExample{
			stockOffer("fc081600019f07000000", "nether_wart", 22, "emerald", 1, 12, 30, 0.05),
			stockOffer("9f07030001df09000000", "emerald", 3, "experience_bottle", 1, 12, 30, 0.05),
		}},
		{"mason", "plains", 1, -456, 250326, []merchantExample{
			stockOffer("9f080a00019f07000000", "clay_ball", 10, "emerald", 1, 16, 2, 0.05),
			stockOffer("9f0701000a9e08000000", "emerald", 1, "brick", 10, 16, 1, 0.05),
		}},
		{"mason", "plains", 2, -456, 250326, []merchantExample{
			stockOffer("011400019f07000000", "stone", 20, "emerald", 1, 16, 10, 0.05),
			stockOffer("9f070100049603000000", "emerald", 1, "chiseled_stone_bricks", 4, 16, 5, 0.05),
		}},
		{"mason", "plains", 3, -456, 250326, []merchantExample{
			stockOffer("9f0701000435000000", "emerald", 1, "dripstone_block", 4, 16, 10, 0.05),
			stockOffer("9f0701000405000000", "emerald", 1, "polished_diorite", 4, 16, 10, 0.05),
		}},
		{"mason", "plains", 4, -456, 250326, []merchantExample{
			stockOffer("9f070100019104000000", "emerald", 1, "black_terracotta", 1, 12, 15, 0.05),
			stockOffer("9f07010001f904000000", "emerald", 1, "gray_glazed_terracotta", 1, 12, 15, 0.05),
		}},
		{"mason", "plains", 5, -456, 250326, []merchantExample{
			stockOffer("9f070100018004000000", "emerald", 1, "quartz_pillar", 1, 12, 30, 0.05),
			stockOffer("9f07010001fe03000000", "emerald", 1, "quartz_block", 1, 12, 30, 0.05),
		}},
		{"shepherd", "plains", 1, -456, 250326, []merchantExample{
			stockOffer("f7011200019f07000000", "gray_wool", 18, "emerald", 1, 16, 2, 0.05),
			stockOffer("ff011200019f07000000", "black_wool", 18, "emerald", 1, 16, 2, 0.05),
		}},
		{"shepherd", "plains", 2, -456, 250326, []merchantExample{
			stockOffer("9f07010001fd01000000", "emerald", 1, "green_wool", 1, 16, 5, 0.05),
			stockOffer("9f070100049b04000000", "emerald", 1, "pink_carpet", 4, 16, 5, 0.05),
		}},
		{"shepherd", "plains", 3, -456, 250326, []merchantExample{
			stockOffer("9f07030001e008000000", "emerald", 3, "lime_bed", 1, 12, 10, 0.05),
			stockOffer("9f07030001e508000000", "emerald", 3, "purple_bed", 1, 12, 10, 0.05),
		}},
		{"shepherd", "plains", 4, -456, 250326, []merchantExample{
			stockOffer("9f07030001940a000000", "emerald", 3, "yellow_banner", 1, 12, 15, 0.05),
			stockOffer("9f070300019a0a000000", "emerald", 3, "purple_banner", 1, 12, 15, 0.05),
		}},
		{"shepherd", "plains", 5, -456, 743425, []merchantExample{
			stockOffer("9f07020003f507000000", "emerald", 2, "painting", 3, 12, 30, 0.05),
		}},
	})
}

func TestMerchantRegionalPoolsParity(t *testing.T) {
	checkSeededMarkets(t, "RegionMarket", []seededMarket{
		{"armorer", "plains", 1, 26, 237468, []merchantExample{
			stockOffer("9f07040001e507000000", "emerald", 4, "iron_boots", 1, 12, 1, 0.2),
			stockOffer("9f07090001e307000000", "emerald", 9, "iron_chestplate", 1, 12, 1, 0.2),
		}},
		{"armorer", "plains", 2, 26, 237468, []merchantExample{
			stockOffer("9f07240001f10a000000", "emerald", 36, "bell", 1, 12, 5, 0.2),
			stockOffer("9f07030001e007000000", "emerald", 3, "chainmail_leggings", 1, 12, 5, 0.2),
		}},
		{"armorer", "plains", 3, 26, 237468, []merchantExample{
			stockOffer("9f07040001df07000000", "emerald", 4, "chainmail_chestplate", 1, 12, 10, 0.2),
			stockOffer("9e070100019f07000000", "diamond", 1, "emerald", 1, 12, 20, 0.05),
		}},
		{"toolsmith", "plains", 1, 26, 237468, []merchantExample{
			stockOffer("9f07010001b607000000", "emerald", 1, "stone_shovel", 1, 12, 1, 0.2),
			stockOffer("9f07010001b907000000", "emerald", 1, "stone_hoe", 1, 12, 1, 0.2),
		}},
		{"toolsmith", "plains", 2, 26, 237468, []merchantExample{
			stockOffer("a4070400019f07000000", "iron_ingot", 4, "emerald", 1, 12, 10, 0.05),
			stockOffer("9f07240001f10a000000", "emerald", 36, "bell", 1, 12, 5, 0.2),
		}},
		{"weaponsmith", "plains", 2, 26, 237468, []merchantExample{
			stockOffer("a4070400019f07000000", "iron_ingot", 4, "emerald", 1, 12, 10, 0.05),
			stockOffer("9f07240001f10a000000", "emerald", 36, "bell", 1, 12, 5, 0.2),
		}},
		{"weaponsmith", "plains", 3, 26, 766328, []merchantExample{
			stockOffer("f2071800019f07000000", "flint", 24, "emerald", 1, 12, 20, 0.05),
		}},
		{"librarian", "plains", 5, 26, 237468, []merchantExample{
			stockOffer("9f070300019a0b000000", "emerald", 3, "yellow_candle", 1, 12, 30, 0.05),
			stockOffer("9f07030001a40b000000", "emerald", 3, "red_candle", 1, 12, 30, 0.05),
		}},
		{"cartographer", "plains", 1, 123, 504918, []merchantExample{
			stockOffer("a1081800019f07000000", "paper", 24, "emerald", 1, 12, 2, 0.05),
			stockOffer("9f07070001ed09000000", "emerald", 7, "map", 1, 12, 1, 0.05),
		}},
		{"cartographer", "plains", 4, 123, 504918, []merchantExample{
			stockOffer("9f07020001940a000000", "emerald", 2, "yellow_banner", 1, 12, 15, 0.05),
			stockOffer("9f070200019c0a000000", "emerald", 2, "brown_banner", 1, 12, 15, 0.05),
		}},
		{"fisherman", "plains", 1, 123, 504918, []merchantExample{
			stockOffer("9c070a00019f07000000", "coal", 10, "emerald", 1, 16, 2, 0.05),
			stockOffer("9f070300019908000000", "emerald", 3, "cod_bucket", 1, 16, 1, 0.05),
		}},
		{"fisherman", "plains", 2, 123, 504918, []merchantExample{
			stockSecond(stockOffer("bf08060006c3080000019f070100", "salmon", 6, "cooked_salmon", 6, 16, 5, 0.05), "emerald", 1),
			stockOffer("9f07020001fe0a000000", "emerald", 2, "campfire", 1, 12, 5, 0.05),
		}},
		{"fisherman", "plains", 4, 123, 761936, []merchantExample{
			stockOffer("c0080600019f07000000", "tropical_fish", 6, "emerald", 1, 12, 30, 0.05),
		}},
		{"fisherman", "plains", 5, 123, 921328, []merchantExample{
			stockOffer("c1080400019f07000000", "pufferfish", 4, "emerald", 1, 12, 30, 0.05),
			stockOffer("fb060100019f07000000", "oak_boat", 1, "emerald", 1, 12, 30, 0.05),
		}},
		{"fletcher", "plains", 1, 123, 504918, []merchantExample{
			stockOffer("9f070100109b07000000", "emerald", 1, "arrow", 16, 12, 1, 0.05),
			stockSecond(stockOffer("5a0a000af2070000019f070100", "gravel", 10, "flint", 10, 12, 1, 0.05), "emerald", 1),
		}},
		{"fletcher", "plains", 2, 123, 504918, []merchantExample{
			stockOffer("f2071a00019f07000000", "flint", 26, "emerald", 1, 12, 10, 0.05),
			stockOffer("9f070200019a07000000", "emerald", 2, "bow", 1, 12, 5, 0.05),
		}},
		{"fletcher", "plains", 3, 123, 504918, []merchantExample{
			stockOffer("d0070e00019f07000000", "string", 14, "emerald", 1, 16, 20, 0.05),
			stockOffer("9f07030001da0a000000", "emerald", 3, "crossbow", 1, 12, 10, 0.05),
		}},
	})
}

func TestWanderingTraderPoolsParity(t *testing.T) {
	checkSeededMarkets(t, "TravelMarket", []seededMarket{
		{"wandering_trader", "plains", 1, 17, 169076, []merchantExample{
			stockPatch(stockOffer("fe080101330100000000019f07000000", "potion", 1, "emerald", 1, 2, 1, 0.05), "buy", "potion_contents", map[string]any{"potion": "minecraft:water"}),
			stockOffer("80090100039f07000000", "fermented_spider_eye", 1, "emerald", 3, 2, 1, 0.05),
			stockOffer("9f07010001a604000000", "emerald", 1, "packed_ice", 1, 6, 1, 0.05),
			stockOffer("9f07010008a801000000", "emerald", 1, "dark_oak_log", 8, 4, 1, 0.05),
			stockOffer("9f07010003c808000000", "emerald", 1, "orange_dye", 3, 12, 1, 0.05),
			stockOffer("9f070100018702000000", "emerald", 1, "azure_bluet", 1, 12, 1, 0.05),
			stockOffer("9f07010003d408000000", "emerald", 1, "green_dye", 3, 12, 1, 0.05),
			stockOffer("9f07010003cc08000000", "emerald", 1, "lime_dye", 3, 12, 1, 0.05),
			stockOffer("9f07010003ce08000000", "emerald", 1, "gray_dye", 3, 12, 1, 0.05),
		}},
	})
}

// A candidate rejected by the villager's region consumes its draw.
// The next value also checks where selection stopped in the pool.
func TestMerchantVariantDrawsParity(t *testing.T) {
	checkSeededMarkets(t, "TownMarket", []seededMarket{
		{"fisherman", "desert", 5, 123, 92720, []merchantExample{
			stockOffer("81070100019f07000000", "jungle_boat", 1, "emerald", 1, 12, 30, 0.05),
			stockOffer("c1080400019f07000000", "pufferfish", 4, "emerald", 1, 12, 30, 0.05),
		}},
		{"fisherman", "jungle", 5, 123, 92720, []merchantExample{
			stockOffer("81070100019f07000000", "jungle_boat", 1, "emerald", 1, 12, 30, 0.05),
			stockOffer("c1080400019f07000000", "pufferfish", 4, "emerald", 1, 12, 30, 0.05),
		}},
		{"fisherman", "plains", 5, 123, 921328, []merchantExample{
			stockOffer("c1080400019f07000000", "pufferfish", 4, "emerald", 1, 12, 30, 0.05),
			stockOffer("fb060100019f07000000", "oak_boat", 1, "emerald", 1, 12, 30, 0.05),
		}},
		{"fisherman", "savanna", 5, 123, 92720, []merchantExample{
			stockOffer("83070100019f07000000", "acacia_boat", 1, "emerald", 1, 12, 30, 0.05),
			stockOffer("c1080400019f07000000", "pufferfish", 4, "emerald", 1, 12, 30, 0.05),
		}},
		{"fisherman", "snow", 5, 123, 92720, []merchantExample{
			stockOffer("fd060100019f07000000", "spruce_boat", 1, "emerald", 1, 12, 30, 0.05),
			stockOffer("c1080400019f07000000", "pufferfish", 4, "emerald", 1, 12, 30, 0.05),
		}},
		{"fisherman", "swamp", 5, 123, 92720, []merchantExample{
			stockOffer("87070100019f07000000", "dark_oak_boat", 1, "emerald", 1, 12, 30, 0.05),
			stockOffer("c1080400019f07000000", "pufferfish", 4, "emerald", 1, 12, 30, 0.05),
		}},
		{"fisherman", "taiga", 5, 123, 92720, []merchantExample{
			stockOffer("fd060100019f07000000", "spruce_boat", 1, "emerald", 1, 12, 30, 0.05),
			stockOffer("c1080400019f07000000", "pufferfish", 4, "emerald", 1, 12, 30, 0.05),
		}},
		{"cartographer", "desert", 4, -12, 827877, []merchantExample{
			stockOffer("9f07020001950a000000", "emerald", 2, "lime_banner", 1, 12, 15, 0.05),
			stockOffer("9f07020001990a000000", "emerald", 2, "cyan_banner", 1, 12, 15, 0.05),
		}},
		{"cartographer", "jungle", 4, -12, 336180, []merchantExample{
			stockOffer("9f070200019d0a000000", "emerald", 2, "green_banner", 1, 12, 15, 0.05),
			stockOffer("9f07070001e609000000", "emerald", 7, "item_frame", 1, 12, 15, 0.05),
		}},
		{"cartographer", "plains", 4, -12, 425383, []merchantExample{
			stockOffer("9f07070001e609000000", "emerald", 7, "item_frame", 1, 12, 15, 0.05),
			stockOffer("9f07020001940a000000", "emerald", 2, "yellow_banner", 1, 12, 15, 0.05),
		}},
		{"cartographer", "savanna", 4, -12, 358795, []merchantExample{
			stockOffer("9f070200019d0a000000", "emerald", 2, "green_banner", 1, 12, 15, 0.05),
			stockOffer("9f070200019e0a000000", "emerald", 2, "red_banner", 1, 12, 15, 0.05),
		}},
		{"cartographer", "snow", 4, -12, 358795, []merchantExample{
			stockOffer("9f07020001990a000000", "emerald", 2, "cyan_banner", 1, 12, 15, 0.05),
			stockOffer("9f070200019e0a000000", "emerald", 2, "red_banner", 1, 12, 15, 0.05),
		}},
		{"cartographer", "swamp", 4, -12, 402471, []merchantExample{
			stockOffer("9f070200019f0a000000", "emerald", 2, "black_banner", 1, 12, 15, 0.05),
			stockOffer("9f070200019a0a000000", "emerald", 2, "purple_banner", 1, 12, 15, 0.05),
		}},
		{"cartographer", "taiga", 4, -12, 255346, []merchantExample{
			stockOffer("9f07020001950a000000", "emerald", 2, "lime_banner", 1, 12, 15, 0.05),
			stockOffer("9f070200019b0a000000", "emerald", 2, "blue_banner", 1, 12, 15, 0.05),
		}},
	})
}
func TestFarmerStewDrawsParity(t *testing.T) {
	checkSeededMarkets(t, "StewMarket", []seededMarket{
		{"farmer", "plains", 4, 0, 311415, []merchantExample{
			stockPatch(stockOffer("9f07010001db0a0100350107a00100", "emerald", 1, "suspicious_stew", 1, 12, 15, 0.05), "sell", "suspicious_stew_effects", nbt.List{Elem: nbt.TagCompound, Items: []any{map[string]any{"id": "minecraft:jump_boost"}}}),
			stockOffer("9f07030001da08000000", "emerald", 3, "cake", 1, 12, 15, 0.05),
		}},
		{"farmer", "plains", 4, 3, 593120, []merchantExample{
			stockPatch(stockOffer("9f07010001db0a01003501160700", "emerald", 1, "suspicious_stew", 1, 12, 15, 0.05), "sell", "suspicious_stew_effects", nbt.List{Elem: nbt.TagCompound, Items: []any{map[string]any{"id": "minecraft:saturation", "duration": int32(7)}}}),
			stockOffer("9f07030001da08000000", "emerald", 3, "cake", 1, 12, 15, 0.05),
		}},
		{"farmer", "plains", 4, 4, 27513, []merchantExample{
			stockOffer("9f07030001da08000000", "emerald", 3, "cake", 1, 12, 15, 0.05),
			stockPatch(stockOffer("9f07010001db0a010035010f6400", "emerald", 1, "suspicious_stew", 1, 12, 15, 0.05), "sell", "suspicious_stew_effects", nbt.List{Elem: nbt.TagCompound, Items: []any{map[string]any{"id": "minecraft:night_vision", "duration": int32(100)}}}),
		}},
		{"farmer", "plains", 4, 6, 744880, []merchantExample{
			stockOffer("9f07030001da08000000", "emerald", 3, "cake", 1, 12, 15, 0.05),
			stockPatch(stockOffer("9f07010001db0a0100350112980200", "emerald", 1, "suspicious_stew", 1, 12, 15, 0.05), "sell", "suspicious_stew_effects", nbt.List{Elem: nbt.TagCompound, Items: []any{map[string]any{"id": "minecraft:poison", "duration": int32(280)}}}),
		}},
		{"farmer", "plains", 4, 10, 764796, []merchantExample{
			stockPatch(stockOffer("9f07010001db0a01003501118c0100", "emerald", 1, "suspicious_stew", 1, 12, 15, 0.05), "sell", "suspicious_stew_effects", nbt.List{Elem: nbt.TagCompound, Items: []any{map[string]any{"id": "minecraft:weakness", "duration": int32(140)}}}),
			stockOffer("9f07030001da08000000", "emerald", 3, "cake", 1, 12, 15, 0.05),
		}},
	})
}
