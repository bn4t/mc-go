//go:build blackbox

package blackbox

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"maps"
	"reflect"
	"strings"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// The item portion of each offer uses two different encodings. These
// records pin the exact predicates, result patch and optional second
// cost separately from the stock and price fields below.
type merchantExample struct {
	source, items string
	saved         map[string]any
}

func merchantExamples() map[string]merchantExample {
	stack := func(id string, count int32) map[string]any {
		return map[string]any{"id": "minecraft:" + id, "count": count}
	}
	with := func(m map[string]any, key string, value any) map[string]any {
		m["components"] = map[string]any{"minecraft:" + key: value}
		return m
	}
	return map[string]merchantExample{
		"wheat": {
			source: `{buy:{id:"minecraft:wheat",count:2},sell:{id:"minecraft:emerald",count:3}}`,
			items:  "d4070200039f07000000",
			saved:  map[string]any{"buy": stack("wheat", 2), "sell": stack("emerald", 3)},
		},
		"paper": {
			source: `{buy:{id:"minecraft:paper",count:4},buyB:{id:"minecraft:emerald",count:1},sell:{id:"minecraft:book",count:2},uses:2,maxUses:15,xp:37,priceMultiplier:0.5f,demand:2,specialPrice:3,rewardExp:0b}`,
			items:  "a108040002a2080000019f070100",
			saved:  map[string]any{"buy": stack("paper", 4), "buyB": stack("emerald", 1), "sell": stack("book", 2), "uses": int32(2), "maxUses": int32(15), "xp": int32(37), "priceMultiplier": float32(.5), "demand": int32(2), "specialPrice": int32(3), "rewardExp": int8(0)},
		},
		"sold": {
			source: `{buy:{id:"minecraft:emerald",count:2},sell:{id:"minecraft:cookie",count:7},uses:9,maxUses:8,specialPrice:-2,demand:-3,priceMultiplier:0.15f}`,
			items:  "9f07020007eb08000000",
			saved:  map[string]any{"buy": stack("emerald", 2), "sell": stack("cookie", 7), "uses": int32(9), "maxUses": int32(8), "specialPrice": int32(-2), "demand": int32(-3), "priceMultiplier": float32(.15)},
		},
		"named": {
			source: `{buy:{id:"minecraft:wheat",count:1,components:{"minecraft:custom_name":"Wanted"}},sell:{id:"minecraft:bread",count:2,components:{"minecraft:custom_name":"Bun"}}}`,
			items:  "d40701010608000657616e74656402d50701000608000342756e00",
			saved:  map[string]any{"buy": with(stack("wheat", 1), "custom_name", "Wanted"), "sell": with(stack("bread", 2), "custom_name", "Bun")},
		},
		"zero": {
			source: `{buy:{id:"minecraft:wheat"},sell:{id:"minecraft:emerald"},maxUses:0,xp:0}`,
			items:  "d4070100019f07000000",
			saved:  map[string]any{"buy": stack("wheat", 1), "sell": stack("emerald", 1), "maxUses": int32(0), "xp": int32(0)},
		},
		"pair": {
			source: `{buy:{id:"wheat",components:{"minecraft:custom_data":{x:1},"minecraft:custom_name":"Wanted"}},sell:{id:"emerald"}}`,
			items:  "d40701020608000657616e746564000a030001780000000100019f07000000",
			saved:  map[string]any{"buy": map[string]any{"id": "minecraft:wheat", "count": int32(1), "components": map[string]any{"minecraft:custom_name": "Wanted", "minecraft:custom_data": map[string]any{"x": int32(1)}}}, "sell": stack("emerald", 1)},
		},
		"large": {
			source: `{buy:{id:"wheat",count:290},sell:{id:"emerald",count:3}}`,
			items:  "d407a20200039f07000000",
			saved:  map[string]any{"buy": stack("wheat", 290), "sell": stack("emerald", 3)},
		},
		"data": {
			source: `{buy:{id:"minecraft:paper",count:3,components:{"minecraft:custom_data":{berry:3}}},sell:{id:"minecraft:paper",components:{"minecraft:custom_name":"Voucher"}}}`,
			items:  "a1080301000a0300056265727279000000030001a108010006080007566f756368657200",
			saved:  map[string]any{"buy": with(stack("paper", 3), "custom_data", map[string]any{"berry": int32(3)}), "sell": with(stack("paper", 1), "custom_name", "Voucher")},
		},
	}
}

type merchantFixture struct {
	kind, region, profession, custom string
	level, xp                        int32
	finalized                        bool
	recipes                          []merchantExample
}

func (f merchantFixture) source() string {
	recipes := make([]string, len(f.recipes))
	for i, r := range f.recipes {
		recipes[i] = r.source
	}
	return "Offers:{Recipes:[" + strings.Join(recipes, ",") + "]}"
}

func (f merchantFixture) check(t *testing.T, data map[string]any, closed bool) {
	t.Helper()
	check := func(key string, want any) {
		t.Helper()
		if !reflect.DeepEqual(data[key], want) {
			t.Fatalf("%s %s = %#v, want %#v", f.kind, key, data[key], want)
		}
	}
	if f.kind == "villager" {
		check("VillagerData", map[string]any{"type": "minecraft:" + f.region, "profession": "minecraft:" + f.profession, "level": f.level})
		check("Xp", f.xp)
		final := int8(0)
		if f.finalized {
			final = 1
		}
		check("VillagerDataFinalized", final)
	} else {
		for _, key := range []string{"VillagerData", "VillagerDataFinalized", "Xp"} {
			check(key, nil)
		}
	}
	offers := map[string]any{}
	if len(f.recipes) > 0 {
		rows := make([]any, len(f.recipes))
		for i, r := range f.recipes {
			fields := maps.Clone(r.saved)
			if closed && f.kind == "villager" {
				delete(fields, "specialPrice")
			}
			rows[i] = fields
		}
		offers["Recipes"] = nbt.List{Elem: nbt.TagCompound, Items: rows}
	}
	check("Offers", offers)
}

func (f merchantFixture) wire(t *testing.T, id int32) []byte {
	t.Helper()
	var b protocol.Buffer
	b.VarInt(id)
	b.VarInt(int32(len(f.recipes)))
	for _, r := range f.recipes {
		raw, err := hex.DecodeString(r.items)
		if err != nil {
			t.Fatal(err)
		}
		b.Raw(raw)
		field := func(key string, def int32) int32 {
			if n, ok := r.saved[key].(int32); ok {
				return n
			}
			return def
		}
		uses, limit := field("uses", 0), field("maxUses", 4)
		b.Bool(uses >= limit)
		b.Int(uses)
		b.Int(limit)
		b.Int(field("xp", 1))
		b.Int(field("specialPrice", 0))
		price, _ := r.saved["priceMultiplier"].(float32)
		b.Float(price)
		b.Int(field("demand", 0))
	}
	b.VarInt(f.level)
	b.VarInt(f.xp)
	b.Bool(f.kind == "villager")
	b.Bool(f.kind == "villager")
	return b.Bytes()
}

// One numbered query follows the interaction and another follows the
// close. Keep watching for duplicate or late menus on both receipts.
func (f merchantFixture) open(p *entityReachProbe, id, win, hand int32, shift bool) {
	t := p.t
	t.Helper()
	before := p.query(id, nil)
	f.check(t, before, false)
	words, ok := before["UUID"].([]int32)
	if !ok || len(words) != 4 {
		t.Fatalf("villager UUID %#v", before["UUID"])
	}
	var uuid [16]byte
	for i, v := range words {
		binary.BigEndian.PutUint32(uuid[i*4:], uint32(v))
	}
	key := "entity.minecraft." + f.kind
	if f.kind == "villager" {
		key += "." + f.profession
	}
	var display any = map[string]any{"translate": key}
	title := map[string]any{"translate": key, "insertion": formatUUID(uuid)}
	if f.custom != "" {
		delete(title, "translate")
		title["text"] = f.custom
		display = f.custom
	}
	title["hover_event"] = map[string]any{"id": "minecraft:" + f.kind, "name": display, "action": "show_entity", "uuid": words}

	var use protocol.Buffer
	use.VarInt(id)
	use.VarInt(hand)
	use.Byte(0)
	use.Bool(shift)
	sendChatWirePacket(t, p.client, server.IDPlayInteractSB, use.Bytes())
	var want []int32
	if win != 0 {
		want = []int32{server.IDPlayOpenScreen, server.IDPlayContainerContent, server.IDPlayMerchantOffers}
	}
	watch := func(q conformance.Packet) {
		switch q.ID {
		case server.IDPlayOpenScreen, server.IDPlayContainerContent, server.IDPlayMerchantOffers, server.IDPlayContainerClose:
		default:
			return
		}
		if len(want) == 0 || want[0] != q.ID {
			t.Fatalf("entity %d menu packet %#x, expected sequence %x", id, q.ID, want)
		}
		want = want[1:]
		switch q.ID {
		case server.IDPlayOpenScreen:
			r := protocol.NewPacketReader(q.Data)
			window, err := r.VarInt()
			menu, e := r.VarInt()
			if err != nil || e != nil || window != win || menu != 19 {
				t.Fatalf("open header %x, want window %d menu 19", q.Data, win)
			}
			body := bytes.NewReader(q.Data[len(q.Data)-r.Remaining():])
			got, err := nbt.ReadUnnamed(body)
			if err != nil || body.Len() != 0 || !reflect.DeepEqual(got, title) {
				t.Fatalf("open title %#v (%v, %d trailing), want %#v", got, err, body.Len(), title)
			}
		case server.IDPlayContainerContent:
			var slots protocol.Buffer
			slots.VarInt(win)
			slots.VarInt(1)
			slots.VarInt(39)
			slots.Raw(make([]byte, 40)) // 3 payments/result, 36 inventory, cursor
			if !bytes.Equal(q.Data, slots.Bytes()) {
				t.Fatalf("initial content %x, want %x", q.Data, slots.Bytes())
			}
		case server.IDPlayMerchantOffers:
			if body := f.wire(t, win); !bytes.Equal(q.Data, body) {
				t.Fatalf("offers %x, want %x", q.Data, body)
			}
		}
	}
	f.check(t, p.query(id, watch), false)
	if len(want) != 0 {
		t.Fatalf("missing merchant packets %x", want)
	}
	if win != 0 {
		var close protocol.Buffer
		close.VarInt(win)
		sendChatWirePacket(t, p.client, server.IDPlayCloseContainerSB, close.Bytes())
	}
	f.check(t, p.query(id, watch), win != 0)
}

func TestMerchantOpeningParity(t *testing.T) {
	runMobAirProbe(t, "BrowseShop", func(p *mobAirProbe) {
		t := p.t
		p.command("gamemode survival")
		p.command("gamerule minecraft:spawn_mobs false")
		cases := merchantExamples()
		wheat, paper, sold := cases["wheat"], cases["paper"], cases["sold"]
		villager := func(region, profession string, level, xp int32, recipes ...merchantExample) merchantFixture {
			return merchantFixture{kind: "villager", region: region, profession: profession, level: level, xp: xp, finalized: true, recipes: recipes}
		}
		novice := func(recipes ...merchantExample) merchantFixture {
			f := villager("plains", "none", 1, 0, recipes...)
			f.finalized = false
			return f
		}
		baker := villager("savanna", "farmer", 2, 30, cases["named"])
		baker.custom = "Wheat"
		trader := merchantFixture{kind: "wandering_trader", custom: "Shop", level: 1, recipes: []merchantExample{wheat, paper, sold}}
		var win int32
		for i, tc := range []struct {
			fixture        merchantFixture
			extra          string
			hand           int32
			shift, blocked bool
		}{
			{villager("swamp", "farmer", 4, 123, wheat, paper, sold), `VillagerData:{type:"minecraft:swamp",profession:"minecraft:farmer",level:4},Xp:123`, 0, false, false},
			{villager("snow", "nitwit", 1, -1, wheat), `VillagerData:{type:"snow",profession:"nitwit",level:1},Xp:-1`, 0, false, false},
			{villager("taiga", "librarian", 7, 12, wheat), `VillagerData:{type:"taiga",profession:"librarian",level:7},Xp:12`, 0, false, false},
			{villager("desert", "farmer", 1, 0, wheat), `VillagerData:{type:"desert",profession:"farmer",level:0}`, 0, false, false},
			{baker, `VillagerData:{type:"savanna",profession:"farmer",level:2},Xp:30,CustomName:"Wheat",Silent:1b`, 0, false, false},
			{trader, `DespawnDelay:1234,CustomName:"Shop",Silent:1b`, 0, false, false},
			{villager("jungle", "cleric", 3, 60, wheat), `VillagerData:{type:"jungle",profession:"cleric",level:3},Xp:60`, 1, false, false},
			{novice(wheat), "Age:-600,Silent:1b", 0, false, true},
			{villager("plains", "farmer", 3, 54, wheat), `VillagerData:{profession:"farmer",level:3},Xp:54`, 0, true, false},
			{villager("taiga", "farmer", 5, 193, wheat), `VillagerData:{type:"taiga",profession:"farmer",level:5},Xp:193`, 1, true, false},
			{novice(cases["zero"]), "Silent:1b", 0, false, false},
			{novice(), "Silent:1b", 0, false, true},
			{novice(cases["data"]), "Age:0", 0, false, false},
			{novice(cases["pair"], cases["large"]), "Age:0", 0, false, false},
			{novice(wheat), "Age:0", 0, false, false},
		} {
			tag := fmt.Sprintf("browse%d", i)
			f := tc.fixture
			cmd := fmt.Sprintf(`summon %s 10.5 -60 .5 {Tags:[%q],NoGravity:1b,NoAI:1b,%s,%s}`, f.kind, tag, tc.extra, f.source())
			if err := p.client.Command(cmd); err != nil {
				t.Fatal(err)
			}
			id := waitEntityAtBB(t, p.client, f.kind, 10.5, -60, .5)
			var window int32
			if !tc.blocked {
				win++
				window = win
			}
			t.Logf("merchant %d (%s), window %d", i, f.kind, window)
			f.open(p.entityReachProbe, id, window, tc.hand, tc.shift)
			p.command("tp @e[tag=" + tag + ",limit=1] 30.5 -60 20.5")
		}
	})
}

// Keep fields outside the current trading model through the same two
// cold loads. The Xp edit forces a real reserialization of this record.
func TestMerchantComponentNativeHandoff(t *testing.T) {
	h := mobHandoff{name: "ColdCost", kind: "villager", tag: "cold_cost"}
	xp := int32(7)
	h.check = func(d map[string]any) {
		t.Helper()
		stack := func(item string) map[string]any {
			return map[string]any{
				"id": "minecraft:" + item, "count": int32(1), "components": map[string]any{"minecraft:tooltip_style": "minecraft:example"},
			}
		}
		row := map[string]any{"buy": stack("wheat"), "sell": stack("emerald")}
		offers := map[string]any{"Recipes": nbt.List{Elem: nbt.TagCompound, Items: []any{row}}}
		if d["Xp"] != xp || !reflect.DeepEqual(d["Offers"], offers) {
			t.Fatalf("native xp=%v offers=%#v, want %d %#v", d["Xp"], d["Offers"], xp, offers)
		}
	}
	h.create = func(p *entityReachProbe) int32 {
		if err := p.client.Command(`summon villager 8.5 -60 9.5 {Tags:["cold_cost"],NoAI:1b,NoGravity:1b,Silent:1b,PersistenceRequired:1b,Xp:7,Offers:{Recipes:[{buy:{id:"wheat",components:{"minecraft:tooltip_style":"minecraft:example"}},sell:{id:"emerald",components:{"minecraft:tooltip_style":"minecraft:example"}}}]}}`); err != nil {
			t.Fatal(err)
		}
		return waitEntityAtBB(t, p.client, h.kind, 8.5, -60, 9.5)
	}
	h.resume = func(p *entityReachProbe, id int32, phase string) {
		h.check(p.query(id, nil))
		if phase == "Go" {
			p.command("data merge entity @e[tag=cold_cost,limit=1] {Xp:19}")
			xp = 19
		}
	}
	h.run(t)
}

func TestMerchantRecipeNativeHandoff(t *testing.T) {
	cases := merchantExamples()
	f := merchantFixture{kind: "villager", region: "swamp", profession: "farmer", level: 2, xp: 6, finalized: true, recipes: []merchantExample{cases["wheat"], cases["named"]}}
	h := mobHandoff{name: "ColdShop", kind: f.kind, tag: "cold_shop"}
	h.check = func(d map[string]any) { f.check(t, d, false) }
	h.create = func(p *entityReachProbe) int32 {
		cmd := `summon villager 8.5 -60 9.5 {Tags:["cold_shop"],NoAI:1b,NoGravity:1b,Silent:1b,PersistenceRequired:1b,VillagerData:{type:"swamp",profession:"farmer",level:2},Xp:6,` + f.source() + "}"
		if err := p.client.Command(cmd); err != nil {
			t.Fatal(err)
		}
		return waitEntityAtBB(t, p.client, f.kind, 8.5, -60, 9.5)
	}
	h.resume = func(p *entityReachProbe, id int32, phase string) {
		f.open(p, id, 1, 0, false)
		if phase == "Go" {
			f.xp = 44
			f.level = 3
			f.recipes = []merchantExample{cases["paper"], cases["data"]}
			p.command("data merge entity @e[tag=cold_shop,limit=1] {Xp:44,VillagerData:{level:3}," + f.source() + "}")
			f.open(p, id, 2, 0, false)
			f.recipes[0].saved = maps.Clone(f.recipes[0].saved)
			delete(f.recipes[0].saved, "specialPrice")
		}
	}
	h.run(t)
}
