package blackbox

import (
	"fmt"
	"math"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

// bucketNameReader lets the NBT decoder consume exactly one component
// from a packet without losing the following component's bytes.
type bucketNameReader struct{ r *protocol.PacketReader }

func (r bucketNameReader) Read(p []byte) (int, error) {
	b, err := r.r.Read(len(p))
	if err != nil {
		return 0, err
	}
	return copy(p, b), nil
}

type bucketNameSlot struct {
	slot              int16
	name              any
	hasName           bool
	data              map[string]any
	salmonSize        int32
	hasSalmonSize     bool
	axolotlVariant    int32
	hasAxolotlVariant bool
	tropical          [3]int32
	hasTropical       [3]bool
}

// bucketNamePacket decodes the pickup's window-zero slot receipt. It
// accepts the name, bucket data and measured fish variant components.
func bucketNamePacket(line string, wantSlot int16, wantID int32) (bucketNameSlot, bool, error) {
	var result bucketNameSlot
	prefix := fmt.Sprintf("%#x:", server.IDPlayContainerSlot)
	if !strings.HasPrefix(line, prefix) {
		return result, false, nil
	}
	r := protocol.NewPacketReader([]byte(strings.TrimPrefix(line, prefix)))
	window, err := r.VarInt()
	if err != nil || window != 0 {
		return result, false, err
	}
	if _, err = r.VarInt(); err != nil {
		return result, false, err
	}
	slot, err := r.Short()
	if err != nil || (wantSlot >= 0 && slot != wantSlot) {
		return result, false, err
	}
	result.slot = slot
	count, err := r.VarInt()
	if err != nil || count <= 0 {
		return result, false, err
	}
	id, err := r.VarInt()
	if err != nil || id != wantID {
		return result, false, err
	}
	added, err := r.VarInt()
	if err != nil {
		return result, false, err
	}
	removed, err := r.VarInt()
	if err != nil {
		return result, false, err
	}
	if count != 1 || removed != 0 {
		return result, false, fmt.Errorf("unexpected count %d or removed components %d", count, removed)
	}
	for range added {
		id, err := r.VarInt()
		if err != nil {
			return result, false, err
		}
		if id == 87 { // salmon/size, VarInt enum
			if result.hasSalmonSize {
				return result, false, fmt.Errorf("duplicate salmon size component")
			}
			result.salmonSize, err = r.VarInt()
			if err != nil {
				return result, false, fmt.Errorf("salmon size: %w", err)
			}
			result.hasSalmonSize = true
			continue
		}
		if id == 105 { // axolotl/variant, VarInt enum
			if result.hasAxolotlVariant {
				return result, false, fmt.Errorf("duplicate axolotl variant component")
			}
			result.axolotlVariant, err = r.VarInt()
			if err != nil {
				return result, false, fmt.Errorf("axolotl variant: %w", err)
			}
			result.hasAxolotlVariant = true
			continue
		}
		if id >= 89 && id <= 91 { // tropical pattern, base color, pattern color
			i := id - 89
			if result.hasTropical[i] {
				return result, false, fmt.Errorf("duplicate tropical fish component %d", id)
			}
			result.tropical[i], err = r.VarInt()
			if err != nil {
				return result, false, fmt.Errorf("tropical fish component %d: %w", id, err)
			}
			result.hasTropical[i] = true
			continue
		}
		if id != 6 && id != 59 {
			remaining, _ := r.Read(r.Remaining())
			return result, false, fmt.Errorf("unexpected bucket component %d; remaining %x", id, remaining)
		}
		value, err := nbt.ReadUnnamed(bucketNameReader{r})
		if err != nil {
			return result, false, fmt.Errorf("bucket component %d: %w", id, err)
		}
		switch id {
		case 6: // custom_name
			result.name, result.hasName = value, true
		case 59: // bucket_entity_data
			var ok bool
			if result.data, ok = value.(map[string]any); !ok {
				return result, false, fmt.Errorf("bucket entity data is %T", value)
			}
		}
	}
	if r.Remaining() != 0 {
		return result, false, fmt.Errorf("trailing slot bytes: %d", r.Remaining())
	}
	return result, true, nil
}

func bucketNameSpawnID(lines []string, typ int32, x float64) int32 {
	return bucketNameSpawnAt(lines, typ, x, -60, 32.5)
}

func bucketNameSpawnAt(lines []string, typ int32, x, y, z float64) int32 {
	for _, line := range lines {
		if !strings.HasPrefix(line, "0x1:") {
			continue
		}
		r := protocol.NewPacketReader([]byte(strings.TrimPrefix(line, "0x1:")))
		eid, e1 := r.VarInt()
		_, e2 := r.UUID()
		entityType, e3 := r.VarInt()
		sx, e4 := r.Double()
		sy, e5 := r.Double()
		sz, e6 := r.Double()
		if e1 == nil && e2 == nil && e3 == nil && e4 == nil && e5 == nil && e6 == nil &&
			entityType == typ && math.Abs(sx-x) < 1e-6 && sy == y && sz == z {
			return eid
		}
	}
	return -1
}

func bucketNameMetadata(lines []string, eid int32) (any, bool, error) {
	prefix := fmt.Sprintf("%#x:", server.IDPlayEntityMetadata)
	for _, line := range lines {
		if !strings.HasPrefix(line, prefix) {
			continue
		}
		r := protocol.NewPacketReader([]byte(strings.TrimPrefix(line, prefix)))
		id, err := r.VarInt()
		if err != nil || id != eid {
			continue
		}
		for {
			index, err := r.Byte()
			if err != nil {
				return nil, false, err
			}
			if index == 0xff || index > 2 {
				break
			}
			kind, err := r.VarInt()
			if err != nil {
				return nil, false, err
			}
			switch index {
			case 0:
				if kind != 0 {
					return nil, false, fmt.Errorf("flags metadata has type %d", kind)
				}
				_, err = r.Byte()
			case 1:
				if kind != 1 {
					return nil, false, fmt.Errorf("air metadata has type %d", kind)
				}
				_, err = r.VarInt()
			case 2:
				if kind != 6 {
					return nil, false, fmt.Errorf("custom name metadata has type %d", kind)
				}
				present, err := r.Byte()
				if err != nil || present != 1 {
					return nil, true, fmt.Errorf("custom name presence=%d: %v", present, err)
				}
				value, err := nbt.ReadUnnamed(bucketNameReader{r})
				return value, true, err
			}
			if err != nil {
				return nil, false, err
			}
		}
	}
	return nil, false, nil
}

func bucketNameBoolMetadata(t *testing.T, lines []string, eid int32, index int) (bool, bool) {
	t.Helper()
	prefix := fmt.Sprintf("%#x:", server.IDPlayEntityMetadata)
	for _, line := range lines {
		if !strings.HasPrefix(line, prefix) {
			continue
		}
		r := protocol.NewPacketReader([]byte(strings.TrimPrefix(line, prefix)))
		id, err := r.VarInt()
		if err != nil || id != eid {
			continue
		}
		body, err := r.Read(r.Remaining())
		if err != nil {
			t.Fatal(err)
		}
		if entry, ok := decodeMetaEntries(t, body)[index]; ok {
			if entry.typ != 8 || len(entry.val) != 1 || entry.val[0] > 1 {
				t.Fatalf("boolean metadata index %d=%+v", index, entry)
			}
			return entry.val[0] == 1, true
		}
	}
	return false, false
}

func bucketNameEntityTag(t *testing.T, pw *protocol.Writer, sink *chatSink, eid, tx int32) map[string]any {
	t.Helper()
	var query protocol.Buffer
	query.VarInt(tx)
	query.VarInt(eid)
	if err := pw.WritePacket(server.IDPlayEntityTagQuerySB, query.Bytes()); err != nil {
		t.Fatal(err)
	}
	return bucketNameReadTag(t, sink, tx)
}

func bucketNameReadTag(t *testing.T, sink *chatSink, tx int32) map[string]any {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		for _, line := range sink.take() {
			prefix := fmt.Sprintf("%#x:", server.IDPlayTagQueryCB)
			if !strings.HasPrefix(line, prefix) {
				continue
			}
			r := protocol.NewPacketReader([]byte(strings.TrimPrefix(line, prefix)))
			got, err := r.VarInt()
			if err != nil || got != tx {
				t.Fatalf("tag transaction=%d want=%d err=%v", got, tx, err)
			}
			value, err := nbt.ReadUnnamed(bucketNameReader{r})
			root, ok := value.(map[string]any)
			if err != nil || !ok || r.Remaining() != 0 {
				t.Fatalf("tag=%#v remaining=%d err=%v", value, r.Remaining(), err)
			}
			return root
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("tag query %d did not receive a response", tx)
	return nil
}

// TestBucketMobNameParity observes the actual owner slot update, then
// releases that same stack and queries the resulting cod. An unnamed cod
// controls component absence; survival main/offhand and creative catch
// exercise the three pickup destinations.
func TestBucketMobNameParity(t *testing.T) {
	tg := requireBlackboxFiles(t, map[string]string{"gamemode": "survival"}, map[string]string{
		"ops.json": opsJSONFor("NameBucket"),
	}, func(s *server.Server) { s.GameMode = server.GameModeSurvival })
	defer tg.cleanup()
	codType, _ := server.EntityTypeID("cod")
	bucketID, _ := world.ItemID("cod_bucket")
	cases := []struct {
		name         string
		hand         int32
		slot         int16
		creative     bool
		named        bool
		fillHotbar   bool
		creativeSlot int16
	}{
		{name: "survival main hand", hand: 0, slot: 36, named: true},
		{name: "survival off hand", hand: 1, slot: 45, named: true},
		{name: "unnamed control", hand: 0, slot: 36},
		{name: "creative hotbar", hand: 0, slot: -1, creative: true, named: true, creativeSlot: 37},
		{name: "creative main inventory", hand: 0, slot: -1, creative: true, named: true, fillHotbar: true, creativeSlot: 9},
	}
	type observation struct {
		slot     bucketNameSlot
		released bool
		name     bool
		nameNBT  bool
		water    bool
	}
	run := func(addr string) []observation {
		c, pr, pw := joinPlayBlackbox(t, addr, "NameBucket")
		defer c.Close()
		sink := newChatSinkTP(pr, pw)
		sink.setCaptureLimit(1 << 16)
		sendCommand(t, pw, "gamerule doMobSpawning false")
		sendCommand(t, pw, "tick freeze")
		sendCommand(t, pw, "tp @s 31.5 -60 32.5 90 0")
		sendCommand(t, pw, "say BUCKET_NAME_READY")
		waitForExactSayBB(t, sink, "BUCKET_NAME_READY", 20*time.Second)
		if err := sendMovePosRotPitch(pw, 31.5, -60, 32.5, 90, 0); err != nil {
			t.Fatal(err)
		}
		var observations []observation
		for i, tc := range cases {
			for _, cmd := range []string{
				"kill @e[type=minecraft:cod]",
				"clear @s",
				"setblock 32 -60 32 minecraft:water",
				"setblock 31 -60 32 minecraft:air",
			} {
				sendCommand(t, pw, cmd)
			}
			mode := "survival"
			if tc.creative {
				mode = "creative"
			}
			sendCommand(t, pw, "gamemode "+mode+" @s")
			handSlot := "weapon.mainhand"
			if tc.hand == 1 {
				handSlot = "weapon.offhand"
			}
			sendCommand(t, pw, "item replace entity @s "+handSlot+" with minecraft:water_bucket")
			if tc.fillHotbar {
				for slot := 1; slot < 9; slot++ {
					sendCommand(t, pw, fmt.Sprintf("item replace entity @s hotbar.%d with minecraft:stone", slot))
				}
			}
			tag := "{Health:2.0f,NoAI:1b,Silent:1b,NoGravity:1b}"
			if tc.named {
				tag = `{Health:2.0f,NoAI:1b,Silent:1b,NoGravity:1b,CustomName:"Coral"}`
			}
			// Unique source positions prevent a delayed spawn from the
			// preceding release from becoming this case's target.
			x := 32.1 + float64(i)*0.2
			sendCommand(t, pw, fmt.Sprintf("summon minecraft:cod %.1f -60 32.5 %s", x, tag))
			// Frozen worlds may defer tracker pairing until a game tick.
			sendCommand(t, pw, "tick step 1")
			marker := fmt.Sprintf("BUCKET_NAME_SPAWN_%d", i)
			sendCommand(t, pw, "say "+marker)
			lines := waitForExactSayBB(t, sink, marker, 20*time.Second)
			deadline := time.Now().Add(10 * time.Second)
			eid := bucketNameSpawnID(lines, codType, x)
			for eid < 0 && time.Now().Before(deadline) {
				lines = append(lines, sink.take()...)
				eid = bucketNameSpawnID(lines, codType, x)
				time.Sleep(20 * time.Millisecond)
			}
			if eid < 0 {
				t.Fatalf("%s %s: cod did not pair", addr, tc.name)
			}
			var interact protocol.Buffer
			interact.VarInt(eid)
			interact.VarInt(tc.hand)
			interact.Raw([]byte{0xf9, 0xff, 0x5f, 0xff, 0x2b, 0x81})
			interact.Bool(false)
			if err := pw.WritePacket(server.IDPlayInteractSB, interact.Bytes()); err != nil {
				t.Fatal(err)
			}
			var obs observation
			found := false
			deadline = time.Now().Add(10 * time.Second)
			for !found && time.Now().Before(deadline) {
				for _, line := range sink.take() {
					var err error
					obs.slot, found, err = bucketNamePacket(line, tc.slot, bucketID)
					if err != nil {
						t.Fatalf("%s %s: decode pickup slot: %v", addr, tc.name, err)
					}
					if found {
						break
					}
				}
				if !found {
					time.Sleep(20 * time.Millisecond)
				}
			}
			if !found {
				t.Fatalf("%s %s: no cod bucket slot receipt", addr, tc.name)
			}
			if tc.creative {
				// Copy the observed stack, even on the pre-fix server where
				// creative insertion chooses a different slot.
				source := "hotbar.1"
				if obs.slot.slot == 9 {
					source = "inventory.0"
				} else if obs.slot.slot != 37 {
					t.Fatalf("%s %s: unexpected pickup slot %d", addr, tc.name, obs.slot.slot)
				}
				sendCommand(t, pw, "item replace entity @s weapon.mainhand from entity @s "+source)
				marker = fmt.Sprintf("BUCKET_NAME_COPY_%d", i)
				sendCommand(t, pw, "say "+marker)
				waitForExactSayBB(t, sink, marker, 10*time.Second)
			}
			sendUseItemAim(t, pw, tc.hand, int32(3000+i), 0, 90)
			// Repeated queries distinguish an action still in flight from
			// a missing result; the exact say barrier also excludes syntax
			// errors that echo the requested marker.
			deadline = time.Now().Add(10 * time.Second)
			for time.Now().Before(deadline) {
				marker = fmt.Sprintf("BUCKET_NAME_CHECK_%d", i)
				sendCommand(t, pw, `execute if entity @e[type=minecraft:cod,nbt={Health:2.0f,NoAI:1b,Silent:1b}] run say BUCKET_NAME_RELEASED`)
				if tc.named {
					sendCommand(t, pw, `execute if entity @e[type=minecraft:cod,name=Coral] run say BUCKET_NAME_MATCH`)
					sendCommand(t, pw, `execute if entity @e[type=minecraft:cod,nbt={CustomName:"Coral"}] run say BUCKET_NAME_NBT`)
				} else {
					sendCommand(t, pw, `execute unless data entity @e[type=minecraft:cod,limit=1] CustomName run say BUCKET_NAME_MATCH`)
				}
				sendCommand(t, pw, "execute if block 31 -60 32 minecraft:water run say BUCKET_NAME_WATER")
				sendCommand(t, pw, "say "+marker)
				lines = waitForExactSayBB(t, sink, marker, 10*time.Second)
				obs.released = structureSaidBB(lines, "BUCKET_NAME_RELEASED")
				obs.name = structureSaidBB(lines, "BUCKET_NAME_MATCH")
				obs.nameNBT = structureSaidBB(lines, "BUCKET_NAME_NBT")
				obs.water = structureSaidBB(lines, "BUCKET_NAME_WATER")
				if obs.released && obs.water {
					break
				}
				time.Sleep(50 * time.Millisecond)
			}
			observations = append(observations, obs)
		}
		return observations
	}
	for _, leg := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		obs := run(leg.addr)
		for i, tc := range cases {
			got := obs[i]
			t.Logf("%s %s: slot=%+v released=%t name=%t nameNBT=%t water=%t", leg.name, tc.name, got.slot, got.released, got.name, got.nameNBT, got.water)
			if tc.creative && got.slot.slot != tc.creativeSlot {
				t.Errorf("%s %s: creative pickup slot %d, want %d", leg.name, tc.name, got.slot.slot, tc.creativeSlot)
			}
			if got.slot.hasName != tc.named || (tc.named && got.slot.name != "Coral") {
				t.Errorf("%s %s: custom_name=%#v present=%t, named=%t", leg.name, tc.name, got.slot.name, got.slot.hasName, tc.named)
			}
			if got.slot.data["Health"] != float32(2) || got.slot.data["NoAI"] != int8(1) || got.slot.data["Silent"] != int8(1) || got.slot.data["NoGravity"] != int8(1) {
				t.Errorf("%s %s: bucket entity data %#v", leg.name, tc.name, got.slot.data)
			}
			if !got.released || !got.name || !got.water {
				t.Errorf("%s %s: released=%t name=%t water=%t", leg.name, tc.name, got.released, got.name, got.water)
			}
			if tc.named && !got.nameNBT {
				t.Errorf("%s %s: CustomName NBT did not match", leg.name, tc.name)
			}
		}
	}
}

// TestBucketStructuredNameParity follows structured names through a real
// catch, the item component on the wire, and release of that same stack.
func TestBucketStructuredNameParity(t *testing.T) {
	tg := requireBlackboxFiles(t, map[string]string{"gamemode": "survival"}, map[string]string{
		"ops.json": opsJSONFor("StructBucket"),
	}, func(s *server.Server) { s.GameMode = server.GameModeSurvival })
	defer tg.cleanup()
	cases := []struct {
		name, input string
		hand        int32
		creative    bool
		want        any
	}{
		{"pure text", `{text:"Pearl"}`, 0, true, "Pearl"},
		{"pure unicode", `{text:"珊瑚 😀"}`, 0, false, "珊瑚 😀"},
		{"styled unicode", `{text:"珊瑚 😀",color:"blue",bold:1b}`, 0, false, map[string]any{"text": "珊瑚 😀", "color": "blue", "bold": int8(1)}},
		{"invalid root color", `{text:"Tide",color:"notacolor"}`, 0, false, "Tide"},
		{"invalid numeric root color", `{text:"Tide",color:5}`, 0, false, "Tide"},
		{"invalid root color with siblings", `{text:"Tide",color:"notacolor",bold:1b,extra:[{text:"Fin",color:"blue"}]}`, 0, false, map[string]any{"text": "Tide", "bold": int8(1), "extra": nbt.List{Elem: nbt.TagCompound, Items: []any{map[string]any{"text": "Fin", "color": "blue"}}}}},
		{"invalid sibling color", `{text:"Tide",extra:[{text:"Fin",color:"notacolor"}]}`, 0, false, map[string]any{"text": "Tide", "extra": nbt.List{Elem: nbt.TagString, Items: []any{"Fin"}}}},
		{"invalid root font", `{text:"Tide",font:"bad space"}`, 0, false, "Tide"},
		{"invalid numeric root font", `{text:"Tide",font:5}`, 0, false, "Tide"},
		{"invalid root font with siblings", `{text:"Tide",font:"UPPER:bad",bold:1b,extra:[{text:"Fin",font:"uniform"}]}`, 0, false, map[string]any{"text": "Tide", "bold": int8(1), "extra": nbt.List{Elem: nbt.TagCompound, Items: []any{map[string]any{"text": "Fin", "font": "minecraft:uniform"}}}}},
		{"invalid sibling font", `{text:"Tide",extra:[{text:"Fin",font:"bad space"}]}`, 0, false, map[string]any{"text": "Tide", "extra": nbt.List{Elem: nbt.TagString, Items: []any{"Fin"}}}},
		{"invalid root flag", `{text:"Tide",bold:"true"}`, 0, false, "Tide"},
		{"invalid root flag with siblings", `{text:"Tide",bold:"true",italic:1b,extra:[{text:"Fin",underlined:1b}]}`, 0, false, map[string]any{"text": "Tide", "italic": int8(1), "extra": nbt.List{Elem: nbt.TagCompound, Items: []any{map[string]any{"text": "Fin", "underlined": int8(1)}}}}},
		{"invalid sibling flag", `{text:"Tide",extra:[{text:"Fin",italic:"false"}]}`, 0, false, map[string]any{"text": "Tide", "extra": nbt.List{Elem: nbt.TagString, Items: []any{"Fin"}}}},
		{"invalid root shadow", `{text:"Tide",shadow_color:"red"}`, 0, false, "Tide"},
		{"invalid sibling shadow", `{text:"Tide",extra:[{text:"Fin",shadow_color:"red"}]}`, 0, false, map[string]any{"text": "Tide", "extra": nbt.List{Elem: nbt.TagString, Items: []any{"Fin"}}}},
		{"mixed numeric shadow", `{text:"Tide",shadow_color:[1.0f,0,0.0d,1b]}`, 0, false, map[string]any{"text": "Tide", "shadow_color": int32(-65536)}},
		{"partial long shadow", `{text:"Tide",shadow_color:[1.0f,0.5f,0.0f,1.0f,0.2f]}`, 0, false, map[string]any{"text": "Tide", "shadow_color": int32(-33024)}},
		{"partial mixed shadow", `{text:"Tide",shadow_color:[1.0f,0.5f,"x",0.0f,1.0f]}`, 0, false, map[string]any{"text": "Tide", "shadow_color": int32(-33024)}},
		{"hex colors", `{text:"Gale",color:"#12abef",extra:[{text:"Fin",color:"#f"},{text:"Named",color:"red"}],hover_event:{action:"show_item",id:"cod_bucket",components:{custom_name:{text:"Hover",color:"#+000abc"},custom_data:{color:"#f"}}}}`, 0, false, map[string]any{
			"text": "Gale", "color": "#12ABEF",
			"extra": nbt.List{Elem: nbt.TagCompound, Items: []any{map[string]any{"text": "Fin", "color": "#00000F"}, map[string]any{"text": "Named", "color": "red"}}},
			"hover_event": map[string]any{"action": "show_item", "id": "minecraft:cod_bucket", "components": map[string]any{
				"minecraft:custom_name": map[string]any{"text": "Hover", "color": "#000ABC"},
				"minecraft:custom_data": map[string]any{"color": "#f"},
			}},
		}},
		{"noncanonical style bytes", `{text:"Tide",bold:2b,italic:-1b,underlined:0b,extra:[{text:"Fin",strikethrough:42b,obfuscated:-3b}],hover_event:{action:"show_item",id:"cod_bucket",components:{custom_name:{text:"Hover",bold:-1b},custom_data:{bold:2b}}}}`, 0, false, map[string]any{
			"text": "Tide", "bold": int8(1), "italic": int8(1), "underlined": int8(0),
			"extra": nbt.List{Elem: nbt.TagCompound, Items: []any{map[string]any{"text": "Fin", "strikethrough": int8(1), "obfuscated": int8(1)}}},
			"hover_event": map[string]any{"action": "show_item", "id": "minecraft:cod_bucket", "components": map[string]any{
				"minecraft:custom_name": map[string]any{"text": "Hover", "bold": int8(1)},
				"minecraft:custom_data": map[string]any{"bold": int8(2)},
			}},
		}},
		{"numeric style flags", `{text:"Tide",bold:2s,italic:256,underlined:0L,strikethrough:1.5f,obfuscated:-0.5d,extra:[{text:"Zero",bold:0s,italic:0,underlined:0L,strikethrough:0.0f,obfuscated:-0.0d}]}`, 0, false, map[string]any{
			"text": "Tide", "bold": int8(1), "italic": int8(1), "underlined": int8(0), "strikethrough": int8(1), "obfuscated": int8(1),
			"extra": nbt.List{Elem: nbt.TagCompound, Items: []any{map[string]any{"text": "Zero", "bold": int8(0), "italic": int8(0), "underlined": int8(0), "strikethrough": int8(0), "obfuscated": int8(0)}}},
		}},
		{"style flags", `{text:"Tide",color:"blue",bold:1b,italic:0b,underlined:1b,strikethrough:1b,obfuscated:1b,extra:[{text:"Fin",bold:1b,italic:0b}]}`, 0, false, map[string]any{"text": "Tide", "color": "blue", "bold": int8(1), "italic": int8(0), "underlined": int8(1), "strikethrough": int8(1), "obfuscated": int8(1), "extra": nbt.List{Elem: nbt.TagCompound, Items: []any{map[string]any{"text": "Fin", "bold": int8(1), "italic": int8(0)}}}}},
		{"style events", `{text:"Gale",font:"minecraft:uniform",click_event:{action:"suggest_command",command:"/help"},hover_event:{action:"show_text",value:"Fish"},insertion:"Tide",extra:[{text:"Fin",font:"minecraft:uniform",click_event:{action:"copy_to_clipboard",value:"copy"}}]}`, 0, false, map[string]any{"text": "Gale", "font": "minecraft:uniform", "click_event": map[string]any{"action": "suggest_command", "command": "/help"}, "hover_event": map[string]any{"action": "show_text", "value": "Fish"}, "insertion": "Tide", "extra": nbt.List{Elem: nbt.TagCompound, Items: []any{map[string]any{"text": "Fin", "font": "minecraft:uniform", "click_event": map[string]any{"action": "copy_to_clipboard", "value": "copy"}}}}}},
		{"style shadow", `{text:"Shadow",shadow_color:-1430532899,extra:[{text:"Fin",shadow_color:0}]}`, 0, false, map[string]any{"text": "Shadow", "shadow_color": int32(-1430532899), "extra": nbt.List{Elem: nbt.TagCompound, Items: []any{map[string]any{"text": "Fin", "shadow_color": int32(0)}}}}},
		{"style shadow vector", `{text:"Shadow",shadow_color:[1.0f,0.5f,0.0f,0.25f]}`, 0, false, map[string]any{"text": "Shadow", "shadow_color": int32(0x3fff7f00)}},
		{"style shadow vector channels", `{text:"Shadow",shadow_color:[-0.1f,1.1f,0.0f,1.0f],extra:[{text:"Fin",shadow_color:[0.0f,0.5f,1.0f,1.0f]}]}`, 0, false, map[string]any{"text": "Shadow", "shadow_color": int32(-1697792), "extra": nbt.List{Elem: nbt.TagCompound, Items: []any{map[string]any{"text": "Fin", "shadow_color": int32(-16744449)}}}}},
		{"nested offhand", `{text:"Blue ",color:"blue",extra:[{text:"Fin",italic:1b}]}`, 1, false, map[string]any{"text": "Blue ", "color": "blue", "extra": nbt.List{Elem: nbt.TagCompound, Items: []any{map[string]any{"text": "Fin", "italic": int8(1)}}}}},
		{"literal extra", `{text:"Blue",color:"blue",extra:[{text:"Fin"}]}`, 0, false, map[string]any{"text": "Blue", "color": "blue", "extra": nbt.List{Elem: nbt.TagString, Items: []any{"Fin"}}}},
		{"mixed extra", `{text:"Blue",color:"blue",extra:[{text:"Fin"},{text:"!",bold:1b}]}`, 0, false, map[string]any{"text": "Blue", "color": "blue", "extra": nbt.List{Elem: nbt.TagCompound, Items: []any{map[string]any{"": "Fin"}, map[string]any{"text": "!", "bold": int8(1)}}}}},
		{"nested extra", `{text:"Blue",color:"blue",extra:[{text:"Fin",italic:1b,extra:[{text:"!"}]}]}`, 0, false, map[string]any{"text": "Blue", "color": "blue", "extra": nbt.List{Elem: nbt.TagCompound, Items: []any{map[string]any{"text": "Fin", "italic": int8(1), "extra": nbt.List{Elem: nbt.TagString, Items: []any{"!"}}}}}}},
		{"translated", `{translate:"entity.minecraft.cod",color:"gold"}`, 0, false, map[string]any{"translate": "entity.minecraft.cod", "color": "gold"}},
		{"translated arguments", `{translate:"chat.type.text",with:[{text:"Skipper"},{text:"Coral",italic:1b}],color:"gold"}`, 0, false, map[string]any{"translate": "chat.type.text", "with": nbt.List{Elem: nbt.TagCompound, Items: []any{map[string]any{"": "Skipper"}, map[string]any{"text": "Coral", "italic": int8(1)}}}, "color": "gold"}},
		{"translation with extra", `{translate:"chat.type.text",with:[{text:"Skipper"},{text:"Coral",italic:1b}],extra:[{text:"!"}]}`, 0, false, map[string]any{"translate": "chat.type.text", "with": nbt.List{Elem: nbt.TagCompound, Items: []any{map[string]any{"": "Skipper"}, map[string]any{"text": "Coral", "italic": int8(1)}}}, "extra": nbt.List{Elem: nbt.TagString, Items: []any{"!"}}}},
		{"numeric text", `{text:"123",color:"red"}`, 0, false, map[string]any{"text": "123", "color": "red"}},
		{"boolean text", `{text:"true",color:"red"}`, 0, false, map[string]any{"text": "true", "color": "red"}},
		{"text list", `["Blue","Fin"]`, 0, false, map[string]any{"text": "Blue", "extra": nbt.List{Elem: nbt.TagString, Items: []any{"Fin"}}}},
		{"compound list", `[{text:"Blue",color:"blue"},{text:"Fin",bold:1b}]`, 0, false, map[string]any{"text": "Blue", "color": "blue", "extra": nbt.List{Elem: nbt.TagCompound, Items: []any{map[string]any{"text": "Fin", "bold": int8(1)}}}}},
		{"mixed siblings", `[{text:"Blue",color:"blue"},{text:"Fin"},{text:"!",bold:1b}]`, 0, false, map[string]any{"text": "Blue", "color": "blue", "extra": nbt.List{Elem: nbt.TagCompound, Items: []any{map[string]any{"": "Fin"}, map[string]any{"text": "!", "bold": int8(1)}}}}},
		{"existing siblings", `[{text:"Blue",color:"blue",extra:[{text:"old",italic:1b}]},{text:"Fin",bold:1b}]`, 0, false, map[string]any{"text": "Blue", "color": "blue", "extra": nbt.List{Elem: nbt.TagCompound, Items: []any{map[string]any{"text": "old", "italic": int8(1)}, map[string]any{"text": "Fin", "bold": int8(1)}}}}},
		{"existing literal sibling", `[{text:"Blue",color:"blue",extra:[{text:"old"}]},{text:"Fin",bold:1b}]`, 0, false, map[string]any{"text": "Blue", "color": "blue", "extra": nbt.List{Elem: nbt.TagCompound, Items: []any{map[string]any{"": "old"}, map[string]any{"text": "Fin", "bold": int8(1)}}}}},
		{"empty text", `{text:""}`, 0, false, ""},
		{"keybind", `{keybind:"key.jump",color:"gold"}`, 0, false, map[string]any{"keybind": "key.jump", "color": "gold"}},
		{"translation fallback", `{translate:"example.missing",fallback:"Tide %s",with:["Coral"]}`, 0, false, map[string]any{"translate": "example.missing", "fallback": "Tide %s", "with": nbt.List{Elem: nbt.TagString, Items: []any{"Coral"}}}},
		{"empty translation key", `{translate:"",fallback:"Tide %s",with:["Coral"]}`, 0, false, map[string]any{"translate": "", "fallback": "Tide %s", "with": nbt.List{Elem: nbt.TagString, Items: []any{"Coral"}}}},
		{"empty translation arguments", `{translate:"example.missing",fallback:"Tide",with:[]}`, 0, false, map[string]any{"translate": "example.missing", "fallback": "Tide"}},
		{"nested empty translation arguments", `{text:"Tide",extra:[{translate:"example.missing",fallback:"Fin",with:[]}]}`, 0, false, map[string]any{"text": "Tide", "extra": nbt.List{Elem: nbt.TagCompound, Items: []any{map[string]any{"translate": "example.missing", "fallback": "Fin"}}}}},
		{"selector with literal separator", `{selector:"@a",separator:{text:" / "},color:"blue"}`, 0, false, map[string]any{"selector": "@a", "separator": " / ", "color": "blue"}},
		{"selector with styled separator", `{selector:"@a",separator:{text:" / ",color:"red"},color:"blue"}`, 0, false, map[string]any{"selector": "@a", "separator": map[string]any{"text": " / ", "color": "red"}, "color": "blue"}},
		{"selector with nested separator", `{selector:"@a",separator:{text:" / ",color:"red",extra:[{text:"!"}]},color:"blue"}`, 0, false, map[string]any{"selector": "@a", "separator": map[string]any{"text": " / ", "color": "red", "extra": nbt.List{Elem: nbt.TagString, Items: []any{"!"}}}, "color": "blue"}},
		{"score", `{score:{name:"Sailor",objective:"tide"},color:"blue"}`, 0, false, map[string]any{"score": map[string]any{"name": "Sailor", "objective": "tide"}, "color": "blue"}},
		{"nbt with literal separator", `{nbt:"Health",entity:"@s",interpret:1b,separator:{text:" / "},color:"blue"}`, 0, false, map[string]any{"nbt": "Health", "entity": "@s", "interpret": int8(1), "separator": " / ", "color": "blue"}},
		{"nbt with invalid empty-extra separator", `{nbt:"Health",entity:"@s",separator:{text:"Fin",extra:[]}}`, 0, false, map[string]any{"nbt": "Health", "entity": "@s"}},
		{"nbt with empty component separator", `{nbt:"Health",entity:"@s",separator:[]}`, 0, false, map[string]any{"nbt": "Health", "entity": "@s"}},
		{"nbt with invalid color separator", `{nbt:"Health",entity:"@s",separator:{text:"Fin",color:"notacolor"}}`, 0, false, map[string]any{"nbt": "Health", "entity": "@s"}},
		{"nbt with invalid font separator", `{nbt:"Health",entity:"@s",separator:{text:"Fin",font:"bad space"}}`, 0, false, map[string]any{"nbt": "Health", "entity": "@s"}},
		{"nbt with invalid flag separator", `{nbt:"Health",entity:"@s",separator:{text:"Fin",bold:"true"}}`, 0, false, map[string]any{"nbt": "Health", "entity": "@s"}},
		{"style shadow vector hover", `{text:"Gale",hover_event:{action:"show_text",value:{text:"Hover",shadow_color:[1.0f,0.5f,0.0f,0.25f]}}}`, 0, false, map[string]any{"text": "Gale", "hover_event": map[string]any{"action": "show_text", "value": map[string]any{"text": "Hover", "shadow_color": int32(0x3fff7f00)}}}},
		{"style shadow vector entity hover", `{text:"Gale",hover_event:{action:"show_entity",id:"minecraft:cod",uuid:[I;1,2,3,4],name:{text:"Hover",shadow_color:[1.0f,0.5f,0.0f,0.25f]}}}`, 0, false, map[string]any{"text": "Gale", "hover_event": map[string]any{"action": "show_entity", "id": "minecraft:cod", "uuid": []int32{1, 2, 3, 4}, "name": map[string]any{"text": "Hover", "shadow_color": int32(0x3fff7f00)}}}},
		{"font and entity hover default namespace", `{text:"Gale",font:"uniform",hover_event:{action:"show_entity",id:"cod",uuid:[I;1,2,3,4],name:{text:"Hover",font:"uniform"}},extra:[{text:"Other",font:"example:custom"}]}`, 0, false, map[string]any{"text": "Gale", "font": "minecraft:uniform", "hover_event": map[string]any{"action": "show_entity", "id": "minecraft:cod", "uuid": []int32{1, 2, 3, 4}, "name": map[string]any{"text": "Hover", "font": "minecraft:uniform"}}, "extra": nbt.List{Elem: nbt.TagCompound, Items: []any{map[string]any{"text": "Other", "font": "example:custom"}}}}},
		{"empty entity namespace", `{text:"Gale",font:":uniform",hover_event:{action:"show_entity",id:":cod",uuid:[I;1,2,3,4]}}`, 0, false, map[string]any{"text": "Gale", "font": "minecraft:uniform", "hover_event": map[string]any{"action": "show_entity", "id": "minecraft:cod", "uuid": []int32{1, 2, 3, 4}}}},
		{"empty item namespace", `{text:"Gale",hover_event:{action:"show_item",id:":cod_bucket",components:{":custom_name":"Fish","!:lore":{}}}}`, 0, false, map[string]any{"text": "Gale", "hover_event": map[string]any{"action": "show_item", "id": "minecraft:cod_bucket", "components": map[string]any{"minecraft:custom_name": "Fish", "!minecraft:lore": map[string]any{}}}}},
		{"style shadow vector item hover", `{text:"Gale",hover_event:{action:"show_item",id:"minecraft:cod_bucket",components:{"minecraft:custom_name":{text:"Hover",shadow_color:[1.0f,0.5f,0.0f,0.25f]},"minecraft:item_name":{text:"Item",shadow_color:[1.0f,0.5f,0.0f,0.25f]},"minecraft:lore":[{text:"Lore",shadow_color:[1.0f,0.5f,0.0f,0.25f]}],"minecraft:custom_data":{shadow_color:[1.0f,0.5f,0.0f,0.25f]}}}}`, 0, false, map[string]any{"text": "Gale", "hover_event": map[string]any{"action": "show_item", "id": "minecraft:cod_bucket", "components": map[string]any{
			"minecraft:custom_name": map[string]any{"text": "Hover", "shadow_color": int32(0x3fff7f00)},
			"minecraft:item_name":   map[string]any{"text": "Item", "shadow_color": int32(0x3fff7f00)},
			"minecraft:lore":        nbt.List{Elem: nbt.TagCompound, Items: []any{map[string]any{"text": "Lore", "shadow_color": int32(0x3fff7f00)}}},
			"minecraft:custom_data": map[string]any{"shadow_color": nbt.List{Elem: nbt.TagFloat, Items: []any{float32(1), float32(.5), float32(0), float32(.25)}}},
		}}}},
		{"item hover default namespace", `{text:"Gale",hover_event:{action:"show_item",id:"cod_bucket",components:{custom_name:{text:"Hover",shadow_color:[1.0f,0.5f,0.0f,0.25f]},custom_data:{shadow_color:[1.0f,0.5f,0.0f,0.25f]}}}}`, 0, false, map[string]any{"text": "Gale", "hover_event": map[string]any{"action": "show_item", "id": "minecraft:cod_bucket", "components": map[string]any{
			"minecraft:custom_name": map[string]any{"text": "Hover", "shadow_color": int32(0x3fff7f00)},
			"minecraft:custom_data": map[string]any{"shadow_color": nbt.List{Elem: nbt.TagFloat, Items: []any{float32(1), float32(.5), float32(0), float32(.25)}}},
		}}}},
		{"nbt interpret flags", `{translate:"example.missing",with:[{nbt:"Health",entity:"@s",interpret:2s},{nbt:"Health",entity:"@s",interpret:0b},{nbt:"Health",entity:"@s"}]}`, 0, false, map[string]any{
			"translate": "example.missing", "with": nbt.List{Elem: nbt.TagCompound, Items: []any{
				map[string]any{"nbt": "Health", "entity": "@s", "interpret": int8(1)},
				map[string]any{"nbt": "Health", "entity": "@s"},
				map[string]any{"nbt": "Health", "entity": "@s"},
			}},
		}},
	}
	run := func(leg, addr string) {
		c, pr, pw := joinPlayBlackbox(t, addr, "StructBucket")
		defer c.Close()
		opening := awaitPlayReadyBlackbox(t, leg, c, pr, pw)
		var arenaChunks [2]bool
		noteChunk := func(data []byte) {
			r := protocol.NewPacketReader(data)
			x, ex := r.Int()
			z, ez := r.Int()
			if ex != nil || ez != nil {
				t.Fatalf("%s: truncated arena chunk", leg)
			}
			if z == 2 && (x == 1 || x == 2) {
				arenaChunks[x-1] = true
			}
		}
		for _, packet := range opening {
			if packet.ID == server.IDPlayChunkData {
				noteChunk(packet.Data)
			}
		}
		sink := newChatSinkTP(pr, pw)
		sink.setCaptureLimit(1 << 20)
		waitStep := func(before int64) []string {
			t.Helper()
			deadline := time.Now().Add(10 * time.Second)
			var capture []string
			attempt := 0
			for time.Now().Before(deadline) {
				sendCommand(t, pw, "time query gametime")
				marker := fmt.Sprintf("STRUCT_TIME_%d_%d", before, attempt)
				sendCommand(t, pw, "say "+marker)
				attempt++
				lines := waitForExactSayBB(t, sink, marker, 10*time.Second)
				capture = append(capture, lines...)
				for _, line := range lines {
					key, args, ok := componentArgs(line)
					if !ok || key != "commands.time.query.gametime" || len(args) == 0 {
						continue
					}
					now, ok := args[0].(int64)
					if !ok {
						t.Fatalf("%s: invalid game time reply %v", leg, args)
					}
					if now == before+1 {
						return capture
					}
					if now > before+1 {
						t.Fatalf("%s: stepped past expected game time: %d -> %d", leg, before, now)
					}
				}
				time.Sleep(20 * time.Millisecond)
			}
			t.Fatalf("%s: one world step did not complete after game time %d", leg, before)
			return nil
		}
		for _, cmd := range []string{"gamerule doMobSpawning false", "tick freeze", "tp @s 31.5 -60 32.5 90 0", "data get entity @s Pos", "say STRUCT_POSITION"} {
			sendCommand(t, pw, cmd)
		}
		lines := waitForExactSayBB(t, sink, "STRUCT_POSITION", 20*time.Second)
		actorSeen := false
		var actorPos [3]float64
		observeReadiness := func(lines []string) {
			for _, line := range lines {
				if strings.HasPrefix(line, fmt.Sprintf("%#x:", server.IDPlayChunkData)) {
					noteChunk([]byte(strings.TrimPrefix(line, fmt.Sprintf("%#x:", server.IDPlayChunkData))))
				}
				if !strings.Contains(line, "data.entity.query") {
					continue
				}
				parsed, valid := parseSNBT(line)
				values, list := parsed.([]any)
				if !valid || !list || len(values) != 3 {
					t.Fatalf("%s: invalid actor position reply", leg)
				}
				for axis := range actorPos {
					var ok bool
					actorPos[axis], ok = hrNum(values[axis])
					if !ok {
						t.Fatalf("%s: invalid actor position component", leg)
					}
				}
				actorSeen = true
			}
		}
		observeReadiness(lines)
		deadline := time.Now().Add(30 * time.Second)
		for (!arenaChunks[0] || !arenaChunks[1]) && time.Now().Before(deadline) {
			observeReadiness(sink.take())
			time.Sleep(20 * time.Millisecond)
		}
		if !arenaChunks[0] || !arenaChunks[1] || !actorSeen || actorPos != [3]float64{31.5, -60, 32.5} {
			t.Fatalf("%s: arena readiness chunks=%v actor=%v seen=%t", leg, arenaChunks, actorPos, actorSeen)
		}
		if err := sendMovePosRotPitch(pw, 31.5, -60, 32.5, 90, 0); err != nil {
			t.Fatal(err)
		}
		checkAxolotlBox := func(stage, name string, expectedX float64, baby bool) {
			t.Helper()
			x, y, z, ok := dataGetPos(t, sink, pw, "@e[type=minecraft:axolotl,limit=1]")
			if !ok || math.IsNaN(x) || math.IsInf(x, 0) || math.Abs(x-expectedX) > 1e-6 || y != -60 || z != 32.5 {
				t.Fatalf("%s %s %s: body position (%g,%g,%g) valid=%t", leg, name, stage, x, y, z, ok)
			}
			for _, probe := range []struct {
				distance float64
				marker   string
			}{{0.1, "STRUCT_BODY_NEAR"}, {0.3, "STRUCT_BODY_OUTER"}} {
				sendCommand(t, pw, fmt.Sprintf("execute if entity @e[type=minecraft:axolotl,x=%.9f,y=%.9f,z=%.9f,dx=0,dy=0,dz=0] run say %s", x+probe.distance, y, z, probe.marker))
			}
			sendCommand(t, pw, "say STRUCT_BODY_END")
			lines := waitForExactSayBB(t, sink, "STRUCT_BODY_END", 10*time.Second)
			near, outer := structureSaidBB(lines, "STRUCT_BODY_NEAR"), structureSaidBB(lines, "STRUCT_BODY_OUTER")
			if !near || outer == baby {
				t.Errorf("%s %s %s: body probes near=%t outer=%t, want true/%t", leg, name, stage, near, outer, !baby)
			}
		}
		for _, fish := range []struct {
			species        string
			variant        string
			size           int32
			ageTag         string
			locked         bool
			growsOnRelease bool
			axolotlVariant int32
			tropical       int32
			tropicalParts  [3]int32
		}{
			{species: "cod"},
			{species: "salmon", variant: "small", size: 0},
			{species: "salmon", variant: "medium", size: 1},
			{species: "salmon", variant: "large", size: 2},
			{species: "pufferfish"},
			{species: "tadpole", ageTag: ",Age:120,AgeLocked:0b"},
			{species: "tadpole", ageTag: ",Age:120,AgeLocked:1b", locked: true},
			{species: "axolotl", axolotlVariant: 0},
			{species: "axolotl", axolotlVariant: 1},
			{species: "axolotl", axolotlVariant: 2},
			{species: "axolotl", axolotlVariant: 3},
			{species: "axolotl", axolotlVariant: 4},
			{species: "axolotl", axolotlVariant: 4, ageTag: ",Age:-120,AgeLocked:0b"},
			{species: "axolotl", axolotlVariant: 4, ageTag: ",Age:-120,AgeLocked:1b", locked: true},
			{species: "axolotl", axolotlVariant: 4, ageTag: ",Age:-2,AgeLocked:0b", growsOnRelease: true},
			{species: "tropical_fish", tropical: 0, tropicalParts: [3]int32{0, 0, 0}},
			{species: "tropical_fish", tropical: 0x0b0e0501, tropicalParts: [3]int32{0x501, 14, 11}},
			{species: "tropical_fish", tropical: 0x030b0200, tropicalParts: [3]int32{0x200, 11, 3}},
		} {
			species := fish.species
			entityType, ok := server.EntityTypeID(species)
			if !ok {
				t.Fatalf("unknown entity type %s", species)
			}
			bucketID, ok := world.ItemID(species + "_bucket")
			if !ok {
				t.Fatalf("unknown bucket item for %s", species)
			}
			for i, tc := range cases {
				// All component shapes are covered for cod; test one mixed
				// component on each additional fish without multiplying the matrix.
				if species != "cod" && tc.name != "mixed extra" {
					continue
				}
				tc.name = strings.TrimSpace(species+" "+fish.variant+fish.ageTag) + " " + tc.name
				for _, cmd := range []string{"kill @e[type=minecraft:cod]", "kill @e[type=minecraft:salmon]", "kill @e[type=minecraft:pufferfish]", "kill @e[type=minecraft:tadpole]", "kill @e[type=minecraft:axolotl]", "kill @e[type=minecraft:tropical_fish]", "clear @s", "setblock 32 -60 32 minecraft:water", "setblock 31 -60 32 minecraft:air"} {
					sendCommand(t, pw, cmd)
				}
				mode := "survival"
				if tc.creative {
					mode = "creative"
				}
				sendCommand(t, pw, "gamemode "+mode+" @s")
				hand := "weapon.mainhand"
				slot := int16(36)
				if tc.hand == 1 {
					hand, slot = "weapon.offhand", 45
				}
				if tc.creative {
					slot = 37
				}
				sendCommand(t, pw, "item replace entity @s "+hand+" with minecraft:water_bucket")
				// Reuse positions once the earlier fish has been removed so
				// additional cases stay within the player's interaction range.
				x := 32.1 + float64(i%40)*0.1
				variantTag := ""
				if fish.variant != "" {
					variantTag = fmt.Sprintf(",type:%q", fish.variant)
				}
				if species == "axolotl" {
					variantTag = fmt.Sprintf(",Variant:%d", fish.axolotlVariant)
					tc.name += fmt.Sprintf(" variant %d", fish.axolotlVariant)
				}
				if species == "tropical_fish" {
					variantTag = fmt.Sprintf(",Variant:%d", fish.tropical)
					tc.name += fmt.Sprintf(" variant %#x", fish.tropical)
				}
				variantTag += fish.ageTag
				var sourceTime int64
				if fish.ageTag != "" {
					sourceTime = gameTimeOf(t, pw, sink)
				}
				sendCommand(t, pw, fmt.Sprintf("summon minecraft:%s %.1f -60 32.5 {Health:2.0f,NoAI:1b,Silent:1b,NoGravity:1b,CustomName:%s%s}", species, x, tc.input, variantTag))
				sendCommand(t, pw, "tick step 1")
				marker := fmt.Sprintf("STRUCT_SPAWN_%d", i)
				sendCommand(t, pw, "say "+marker)
				lines := waitForExactSayBB(t, sink, marker, 20*time.Second)
				deadline := time.Now().Add(10 * time.Second)
				eid := bucketNameSpawnID(lines, entityType, x)
				for eid < 0 && time.Now().Before(deadline) {
					lines = append(lines, sink.take()...)
					eid = bucketNameSpawnID(lines, entityType, x)
					time.Sleep(20 * time.Millisecond)
				}
				if eid < 0 {
					t.Fatalf("%s %s: fish did not pair", leg, tc.name)
				}
				var sourceMeta any
				var metaFound bool
				var metaErr error
				var sourceLocked, sourceLockPresent bool
				var sourceBaby, sourceBabyPresent bool
				deadline = time.Now().Add(10 * time.Second)
				for time.Now().Before(deadline) {
					sourceMeta, metaFound, metaErr = bucketNameMetadata(lines, eid)
					if fish.ageTag != "" {
						sourceLocked, sourceLockPresent = bucketNameBoolMetadata(t, lines, eid, 17)
					}
					if species == "axolotl" && fish.ageTag != "" {
						sourceBaby, sourceBabyPresent = bucketNameBoolMetadata(t, lines, eid, 16)
					}
					if (metaFound || metaErr != nil) && (!fish.locked || sourceLockPresent) && (species != "axolotl" || fish.ageTag == "" || sourceBabyPresent) {
						break
					}
					lines = append(lines, sink.take()...)
					time.Sleep(20 * time.Millisecond)
				}
				if !metaFound || metaErr != nil || !reflect.DeepEqual(sourceMeta, tc.want) {
					t.Errorf("%s %s: source name metadata=%#v present=%t err=%v", leg, tc.name, sourceMeta, metaFound, metaErr)
				}
				if fish.ageTag != "" {
					if sourceLockPresent != fish.locked || (sourceLockPresent && !sourceLocked) {
						t.Errorf("%s %s: source lock metadata=%t present=%t", leg, tc.name, sourceLocked, sourceLockPresent)
					}
					if species == "axolotl" && (!sourceBabyPresent || !sourceBaby) {
						t.Errorf("%s %s: source baby metadata=%t present=%t", leg, tc.name, sourceBaby, sourceBabyPresent)
					}
					waitStep(sourceTime)
				}
				// Query the paired entity directly. This also observes mixed
				// component lists that SNBT selector syntax can normalize.
				sourceTag := bucketNameEntityTag(t, pw, sink, eid, int32(10000+i))
				if name, present := sourceTag["CustomName"]; !present || !reflect.DeepEqual(name, tc.want) {
					t.Errorf("%s %s: source CustomName=%#v present=%t, want %#v", leg, tc.name, name, present, tc.want)
				}
				if fish.variant != "" && sourceTag["type"] != fish.variant {
					t.Errorf("%s %s: source type=%#v", leg, tc.name, sourceTag["type"])
				}
				if species == "axolotl" && sourceTag["Variant"] != fish.axolotlVariant {
					t.Errorf("%s %s: source Variant=%#v, want %d", leg, tc.name, sourceTag["Variant"], fish.axolotlVariant)
				}
				if species == "axolotl" && (fish.ageTag != "" || fish.axolotlVariant == 0) {
					checkAxolotlBox("source", tc.name, x, fish.ageTag != "")
				}
				if species == "tropical_fish" && sourceTag["Variant"] != fish.tropical {
					t.Errorf("%s %s: source Variant=%#v, want %d", leg, tc.name, sourceTag["Variant"], fish.tropical)
				}
				if species == "tadpole" {
					wantAge, wantLock := int32(121), int8(0)
					if fish.locked {
						wantAge, wantLock = 120, 1
					}
					if sourceTag["Age"] != wantAge || sourceTag["AgeLocked"] != wantLock {
						t.Errorf("%s %s: source age=%#v lock=%#v, want %d/%d", leg, tc.name, sourceTag["Age"], sourceTag["AgeLocked"], wantAge, wantLock)
					}
				}
				if species == "axolotl" && fish.ageTag != "" {
					wantAge, wantLock := int32(-119), int8(0)
					if fish.locked {
						wantAge, wantLock = -120, 1
					} else if fish.growsOnRelease {
						wantAge = -1
					}
					if sourceTag["Age"] != wantAge || sourceTag["AgeLocked"] != wantLock {
						t.Errorf("%s %s: source age=%#v lock=%#v, want %d/%d", leg, tc.name, sourceTag["Age"], sourceTag["AgeLocked"], wantAge, wantLock)
					}
				}
				var interact protocol.Buffer
				interact.VarInt(eid)
				interact.VarInt(tc.hand)
				interact.Raw([]byte{0xf9, 0xff, 0x5f, 0xff, 0x2b, 0x81})
				interact.Bool(false)
				if err := pw.WritePacket(server.IDPlayInteractSB, interact.Bytes()); err != nil {
					t.Fatal(err)
				}
				var got bucketNameSlot
				found := false
				deadline = time.Now().Add(10 * time.Second)
				for !found && time.Now().Before(deadline) {
					for _, line := range sink.take() {
						var err error
						got, found, err = bucketNamePacket(line, slot, bucketID)
						if err != nil {
							t.Fatalf("%s %s: decode bucket slot: %v", leg, tc.name, err)
						}
						if found {
							break
						}
					}
					if !found {
						time.Sleep(20 * time.Millisecond)
					}
				}
				if !found {
					t.Fatalf("%s %s: no bucket slot receipt", leg, tc.name)
				}
				t.Logf("%s %s: custom_name=%#v present=%t salmon_size=%d present=%t", leg, tc.name, got.name, got.hasName, got.salmonSize, got.hasSalmonSize)
				if species == "tadpole" {
					wantAge, wantLock := int32(121), int8(0)
					if fish.locked {
						wantAge, wantLock = 120, 1
					}
					if got.data["Age"] != wantAge || got.data["AgeLocked"] != wantLock {
						t.Errorf("%s %s: bucket age=%#v lock=%#v, want %d/%d", leg, tc.name, got.data["Age"], got.data["AgeLocked"], wantAge, wantLock)
					}
				}
				if species == "axolotl" && fish.ageTag != "" {
					wantAge, wantLock := int32(-119), int8(0)
					if fish.locked {
						wantAge, wantLock = -120, 1
					} else if fish.growsOnRelease {
						wantAge = -1
					}
					if got.data["Age"] != wantAge || got.data["AgeLocked"] != wantLock {
						t.Errorf("%s %s: bucket age=%#v lock=%#v, want %d/%d", leg, tc.name, got.data["Age"], got.data["AgeLocked"], wantAge, wantLock)
					}
				}
				if !got.hasName || !reflect.DeepEqual(got.name, tc.want) {
					t.Errorf("%s %s: custom_name=%#v present=%t, want %#v", leg, tc.name, got.name, got.hasName, tc.want)
				}
				if got.data["Health"] != float32(2) || got.data["NoAI"] != int8(1) || got.data["Silent"] != int8(1) || got.data["NoGravity"] != int8(1) {
					t.Errorf("%s %s: bucket entity data %#v", leg, tc.name, got.data)
				}
				if got.hasSalmonSize != (species == "salmon") || (got.hasSalmonSize && got.salmonSize != fish.size) {
					t.Errorf("%s %s: salmon size=%d present=%t, want=%d present=%t", leg, tc.name, got.salmonSize, got.hasSalmonSize, fish.size, species == "salmon")
				}
				if got.hasAxolotlVariant != (species == "axolotl") || (got.hasAxolotlVariant && got.axolotlVariant != fish.axolotlVariant) {
					t.Errorf("%s %s: axolotl variant=%d present=%t, want=%d present=%t", leg, tc.name, got.axolotlVariant, got.hasAxolotlVariant, fish.axolotlVariant, species == "axolotl")
				}
				for part := range got.tropical {
					if got.hasTropical[part] != (species == "tropical_fish") || (got.hasTropical[part] && got.tropical[part] != fish.tropicalParts[part]) {
						t.Errorf("%s %s: tropical component %d=%d present=%t, want=%d present=%t", leg, tc.name, part, got.tropical[part], got.hasTropical[part], fish.tropicalParts[part], species == "tropical_fish")
					}
				}
				sendCommand(t, pw, "execute unless entity @e[type=minecraft:"+species+"] run say STRUCT_SOURCE_REMOVED")
				marker = fmt.Sprintf("STRUCT_PICKUP_%d", i)
				sendCommand(t, pw, "say "+marker)
				if !structureSaidBB(waitForExactSayBB(t, sink, marker, 10*time.Second), "STRUCT_SOURCE_REMOVED") {
					t.Errorf("%s %s: source fish remained after pickup", leg, tc.name)
				}
				if tc.creative {
					sendCommand(t, pw, "item replace entity @s weapon.mainhand from entity @s hotbar.1")
					marker = fmt.Sprintf("STRUCT_COPY_%d", i)
					sendCommand(t, pw, "say "+marker)
					lines = waitForExactSayBB(t, sink, marker, 10*time.Second)
					copied := false
					for _, line := range lines {
						copySlot, ok, err := bucketNamePacket(line, 36, bucketID)
						if err != nil {
							t.Fatalf("%s %s: decode copied slot: %v", leg, tc.name, err)
						}
						if ok && copySlot.hasName && reflect.DeepEqual(copySlot.name, tc.want) && reflect.DeepEqual(copySlot.data, got.data) {
							copied = true
						}
					}
					if !copied {
						t.Errorf("%s %s: copied bucket did not retain its name and data", leg, tc.name)
					}
				}
				var releaseTime int64
				if fish.ageTag != "" {
					releaseTime = gameTimeOf(t, pw, sink)
				}
				sendUseItemAim(t, pw, tc.hand, int32(5000+i), 0, 90)
				// Wait for the applied use before stepping: command processing
				// can overtake the item action. Retain all spawn and metadata
				// packets across the receipt and subsequent tracker step.
				released, water := false, false
				stepped := false
				var releaseLines []string
				releasedID := int32(-1)
				var releaseMeta any
				metaFound, metaErr = false, nil
				var releaseLocked, releaseLockPresent bool
				var releaseBaby, releaseBabyPresent bool
				deadline = time.Now().Add(10 * time.Second)
				for time.Now().Before(deadline) {
					sendCommand(t, pw, `execute if entity @e[type=minecraft:`+species+`,nbt={Health:2.0f,NoAI:1b,Silent:1b}] run say STRUCT_RELEASE`)
					sendCommand(t, pw, "execute if block 31 -60 32 minecraft:water run say STRUCT_WATER")
					marker = fmt.Sprintf("STRUCT_CHECK_%d", i)
					sendCommand(t, pw, "say "+marker)
					lines = waitForExactSayBB(t, sink, marker, 10*time.Second)
					releaseLines = append(releaseLines, lines...)
					releasedID = bucketNameSpawnID(releaseLines, entityType, 31.5)
					if releasedID >= 0 {
						releaseMeta, metaFound, metaErr = bucketNameMetadata(releaseLines, releasedID)
						if fish.ageTag != "" {
							releaseLocked, releaseLockPresent = bucketNameBoolMetadata(t, releaseLines, releasedID, 17)
						}
						if species == "axolotl" && fish.ageTag != "" {
							releaseBaby, releaseBabyPresent = bucketNameBoolMetadata(t, releaseLines, releasedID, 16)
						}
					}
					released = structureSaidBB(lines, "STRUCT_RELEASE")
					water = structureSaidBB(lines, "STRUCT_WATER")
					if released && water && !stepped {
						sendCommand(t, pw, "tick step 1")
						stepped = true
					}
					if stepped && releasedID >= 0 && released && water && (metaFound || metaErr != nil) && (!fish.locked || releaseLockPresent) && (species != "axolotl" || fish.ageTag == "" || releaseBabyPresent) {
						break
					}
					time.Sleep(50 * time.Millisecond)
				}
				if releasedID < 0 || !released || !water {
					for _, line := range releaseLines {
						if strings.HasPrefix(line, fmt.Sprintf("%#x:", server.IDPlaySpawnEntity)) {
							r := protocol.NewPacketReader([]byte(strings.TrimPrefix(line, fmt.Sprintf("%#x:", server.IDPlaySpawnEntity))))
							id, _ := r.VarInt()
							_, _ = r.UUID()
							typ, _ := r.VarInt()
							x, _ := r.Double()
							y, _ := r.Double()
							z, _ := r.Double()
							t.Logf("%s %s: release capture spawn id=%d type=%d pos=(%g,%g,%g)", leg, tc.name, id, typ, x, y, z)
						}
						if key, args, ok := componentArgs(line); ok && strings.Contains(key, "tick.step") {
							t.Logf("%s %s: release tick reply %s %v", leg, tc.name, key, args)
						}
					}
					t.Errorf("%s %s: released entity=%d data=%t water=%t", leg, tc.name, releasedID, released, water)
				} else {
					if !metaFound || metaErr != nil || !reflect.DeepEqual(releaseMeta, tc.want) {
						t.Errorf("%s %s: released name metadata=%#v present=%t err=%v", leg, tc.name, releaseMeta, metaFound, metaErr)
					}
					if fish.ageTag != "" {
						if releaseLockPresent != fish.locked || (releaseLockPresent && !releaseLocked) {
							t.Errorf("%s %s: released lock metadata=%t present=%t", leg, tc.name, releaseLocked, releaseLockPresent)
						}
						if species == "axolotl" && (!releaseBabyPresent || !releaseBaby) {
							t.Errorf("%s %s: released baby metadata=%t present=%t", leg, tc.name, releaseBaby, releaseBabyPresent)
						}
						releaseLines = append(releaseLines, waitStep(releaseTime)...)
					}
					if fish.growsOnRelease {
						grown, sawBaby, sawAdult := false, false, false
						deadline := time.Now().Add(10 * time.Second)
						for time.Now().Before(deadline) {
							sendCommand(t, pw, "execute if entity @e[type=minecraft:axolotl,nbt={Age:0},limit=1] run say STRUCT_GROWN")
							sendCommand(t, pw, "say STRUCT_GROWTH_END")
							lines := waitForExactSayBB(t, sink, "STRUCT_GROWTH_END", 10*time.Second)
							releaseLines = append(releaseLines, lines...)
							grown = grown || structureSaidBB(lines, "STRUCT_GROWN")
							sawBaby, sawAdult = false, false
							for _, line := range releaseLines {
								baby, present := bucketNameBoolMetadata(t, []string{line}, releasedID, 16)
								if present && baby {
									sawBaby = true
								} else if present && sawBaby {
									sawAdult = true
								}
							}
							if grown && sawBaby && sawAdult {
								break
							}
							time.Sleep(20 * time.Millisecond)
						}
						if !grown || !sawBaby || !sawAdult {
							t.Errorf("%s %s: age-zero receipt=%t, metadata baby=%t adult=%t", leg, tc.name, grown, sawBaby, sawAdult)
						}
					}
					releasedTag := bucketNameEntityTag(t, pw, sink, releasedID, int32(11000+i))
					if name, present := releasedTag["CustomName"]; !present || !reflect.DeepEqual(name, tc.want) {
						t.Errorf("%s %s: released CustomName=%#v present=%t, want %#v", leg, tc.name, name, present, tc.want)
					}
					if tc.name == "cod style flags" || tc.name == "cod style events" || tc.name == "cod style shadow" || tc.name == "cod style shadow vector" || tc.name == "cod style shadow vector channels" {
						sendCommand(t, pw, "data get entity @e[type=minecraft:cod,limit=1] Health")
						sendCommand(t, pw, "say STRUCT_STYLE_REPLY_END")
						matched := false
						wantDisplay := tc.want.(map[string]any)
						if tc.name == "cod style events" {
							wantDisplay = map[string]any{
								"text": "Gale", "font": "minecraft:uniform", "insertion": "Tide",
								"hover_event": map[string]any{"action": "show_text", "value": "Fish"},
								"extra":       nbt.List{Elem: nbt.TagCompound, Items: []any{map[string]any{"text": "Fin", "font": "minecraft:uniform"}}},
							}
						}
						for _, line := range waitForExactSayBB(t, sink, "STRUCT_STYLE_REPLY_END", 10*time.Second) {
							key, args, ok := componentArgs(line)
							if !ok || key != "commands.data.entity.query" || len(args) != 2 {
								continue
							}
							name, ok := args[0].(map[string]any)
							hover, _ := name["hover_event"].(map[string]any)
							matched = ok && hover["action"] == "show_entity" && reflect.DeepEqual(hover["name"], wantDisplay)
							for field, value := range wantDisplay {
								if field == "hover_event" || field == "insertion" {
									continue // the entity decoration replaces these fields
								}
								matched = matched && reflect.DeepEqual(name[field], value)
							}
							if _, hasClick := name["click_event"]; hasClick {
								matched = false
							}
							if !matched {
								t.Logf("%s %s: released display name=%#v", leg, tc.name, name)
							}
						}
						if !matched {
							t.Errorf("%s %s: released entity display name did not retain its style", leg, tc.name)
						}
					}
					if fish.variant != "" && releasedTag["type"] != fish.variant {
						t.Errorf("%s %s: released type=%#v, want %s", leg, tc.name, releasedTag["type"], fish.variant)
					}
					if species == "axolotl" && releasedTag["Variant"] != fish.axolotlVariant {
						t.Errorf("%s %s: released Variant=%#v, want %d", leg, tc.name, releasedTag["Variant"], fish.axolotlVariant)
					}
					if species == "axolotl" && (fish.ageTag != "" || fish.axolotlVariant == 0) {
						checkAxolotlBox("released", tc.name, 31.5, fish.ageTag != "" && !fish.growsOnRelease)
					}
					if species == "tropical_fish" && releasedTag["Variant"] != fish.tropical {
						t.Errorf("%s %s: released Variant=%#v, want %d", leg, tc.name, releasedTag["Variant"], fish.tropical)
					}
					if species == "tadpole" {
						wantAge, wantLock := int32(122), int8(0)
						if fish.locked {
							wantAge, wantLock = 120, 1
						}
						if releasedTag["Age"] != wantAge || releasedTag["AgeLocked"] != wantLock {
							t.Errorf("%s %s: released age=%#v lock=%#v, want %d/%d", leg, tc.name, releasedTag["Age"], releasedTag["AgeLocked"], wantAge, wantLock)
						}
					}
					if species == "axolotl" && fish.ageTag != "" {
						wantAge, wantLock := int32(-118), int8(0)
						if fish.locked {
							wantAge, wantLock = -120, 1
						} else if fish.growsOnRelease {
							wantAge = 0
						}
						if releasedTag["Age"] != wantAge || releasedTag["AgeLocked"] != wantLock {
							t.Errorf("%s %s: released age=%#v lock=%#v, want %d/%d", leg, tc.name, releasedTag["Age"], releasedTag["AgeLocked"], wantAge, wantLock)
						}
					}
				}
			}
		}
	}
	for _, leg := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		run(leg.name, leg.addr)
	}
}

// TestBucketStructuredNameIngressParity exercises item-command and creative
// slot ingress separately, then releases the retained stack from each hand.
func TestBucketStructuredNameIngressParity(t *testing.T) {
	tg := requireBlackboxFiles(t, map[string]string{"gamemode": "creative"}, map[string]string{
		"ops.json": opsJSONFor("IngressBucket"),
	}, func(s *server.Server) { s.GameMode = server.GameModeCreative })
	defer tg.cleanup()
	bucketID, _ := world.ItemID("cod_bucket")
	data := map[string]any{"Health": float32(2), "NoAI": int8(1), "Silent": int8(1)}
	for _, leg := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		c, pr, pw := joinPlayBlackbox(t, leg.addr, "IngressBucket")
		sink := newChatSinkTP(pr, pw)
		sink.setCaptureLimit(1 << 16)
		for _, cmd := range []string{"gamerule doMobSpawning false", "tick freeze", "tp @s 31.5 -60 32.5 90 0", "say INGRESS_READY"} {
			sendCommand(t, pw, cmd)
		}
		waitForExactSayBB(t, sink, "INGRESS_READY", 20*time.Second)
		if err := sendMovePosRotPitch(pw, 31.5, -60, 32.5, 90, 0); err != nil {
			t.Fatal(err)
		}
		for i, tc := range []struct {
			mode, inputColor, outputColor, boldSNBT string
			inputBold                               any
		}{
			{"command", "blue", "blue", "1b", int8(1)},
			{"command", "#12abef", "#12ABEF", "1b", int8(1)},
			{"command", "blue", "blue", "2s", int16(2)},
			{"creative slot", "#12abef", "#12ABEF", "1b", int8(1)},
			{"creative slot", "blue", "blue", "2s", int16(2)},
			{"creative slot", "blue", "blue", "1b", int8(1)},
		} {
			mode := tc.mode + " " + tc.inputColor + " bold=" + tc.boldSNBT
			inputName := map[string]any{"text": "123", "color": tc.inputColor, "bold": tc.inputBold}
			wantName := map[string]any{"text": "123", "color": tc.outputColor, "bold": int8(1)}
			wantBracket := map[string]any{
				"color": "white", "translate": "chat.square_brackets",
				"hover_event": map[string]any{"action": "show_item", "id": "minecraft:cod_bucket", "components": map[string]any{
					"minecraft:custom_name": wantName, "minecraft:bucket_entity_data": data,
				}},
				"with": nbt.List{Elem: nbt.TagCompound, Items: []any{map[string]any{
					"text": "", "italic": int8(1), "extra": nbt.List{Elem: nbt.TagCompound, Items: []any{wantName}},
				}}},
			}
			for _, cmd := range []string{"kill @e[type=minecraft:cod]", "clear @s", "setblock 31 -60 32 minecraft:air", "say INGRESS_SETUP"} {
				sendCommand(t, pw, cmd)
			}
			waitForExactSayBB(t, sink, "INGRESS_SETUP", 10*time.Second)
			var lines []string
			var slot int16 = 36
			hand := int32(0)
			if tc.mode == "command" {
				sendCommand(t, pw, fmt.Sprintf(`item replace entity @s weapon.mainhand with minecraft:cod_bucket[custom_name={text:"123",color:%q,bold:%s},bucket_entity_data={Health:2.0f,NoAI:1b,Silent:1b}]`, tc.inputColor, tc.boldSNBT))
			} else {
				var body protocol.Buffer
				body.Short(36)
				body.VarInt(1)
				body.VarInt(bucketID)
				body.VarInt(2)
				body.VarInt(0)
				for _, field := range []struct {
					id    int32
					value any
				}{{6, inputName}, {59, data}} {
					var payload protocol.Buffer
					if err := nbt.WriteUnnamed(&payload, field.value); err != nil {
						t.Fatal(err)
					}
					body.VarInt(field.id)
					body.VarInt(int32(payload.Len()))
					body.Raw(payload.Bytes())
				}
				if err := pw.WritePacket(server.IDPlayCreativeSlotSB, body.Bytes()); err != nil {
					t.Fatal(err)
				}
				// The following client-status response is a packet-owner receipt:
				// command feedback alone can precede the creative slot edit.
				var stats protocol.Buffer
				stats.VarInt(1)
				if err := pw.WritePacket(server.IDPlayClientStatusSB, stats.Bytes()); err != nil {
					t.Fatal(err)
				}
				receipt := false
				deadline := time.Now().Add(10 * time.Second)
				for !receipt && time.Now().Before(deadline) {
					for _, line := range sink.take() {
						if strings.HasPrefix(line, fmt.Sprintf("%#x:", server.LatestVersion().IDs.PlayAwardStats)) {
							receipt = true
						}
					}
					if !receipt {
						time.Sleep(20 * time.Millisecond)
					}
				}
				if !receipt {
					t.Fatalf("%s creative slot: missing owner receipt", leg.name)
				}
				// Copying the actual retained stack also produces a slot receipt.
				slot, hand = 45, 1
				sendCommand(t, pw, "item replace entity @s weapon.offhand from entity @s weapon.mainhand")
			}
			marker := fmt.Sprintf("INGRESS_SLOT_%d", i)
			sendCommand(t, pw, "say "+marker)
			lines = waitForExactSayBB(t, sink, marker, 10*time.Second)
			replyFound := false
			for _, line := range lines {
				if key, args, ok := componentArgs(line); ok && key == "commands.item.entity.set.success.single" {
					replyFound = true
					if len(args) != 2 || !reflect.DeepEqual(args[1], wantBracket) {
						t.Errorf("%s %s: item reply args=%#v", leg.name, mode, args)
					}
				}
			}
			if !replyFound {
				t.Errorf("%s %s: item command success reply missing", leg.name, mode)
			}
			var got bucketNameSlot
			found := false
			for _, line := range lines {
				var err error
				got, found, err = bucketNamePacket(line, slot, bucketID)
				if err != nil {
					t.Fatalf("%s %s: decode slot: %v", leg.name, mode, err)
				}
				if found {
					break
				}
			}
			if !found || !got.hasName || !reflect.DeepEqual(got.name, wantName) || !reflect.DeepEqual(got.data, data) {
				t.Errorf("%s %s: slot found=%t name=%#v data=%#v", leg.name, mode, found, got.name, got.data)
			}
			sendUseItemAim(t, pw, hand, int32(6000+i), 0, 90)
			matched, water := false, false
			deadline := time.Now().Add(10 * time.Second)
			for time.Now().Before(deadline) {
				sendCommand(t, pw, fmt.Sprintf(`execute if entity @e[type=minecraft:cod,nbt={CustomName:{text:"123",color:%q,bold:1b},Health:2.0f,NoAI:1b,Silent:1b}] run say INGRESS_COD`, tc.outputColor))
				sendCommand(t, pw, "execute if block 31 -60 32 minecraft:water run say INGRESS_WATER")
				marker = fmt.Sprintf("INGRESS_CHECK_%d", i)
				sendCommand(t, pw, "say "+marker)
				lines = waitForExactSayBB(t, sink, marker, 10*time.Second)
				matched, water = structureSaidBB(lines, "INGRESS_COD"), structureSaidBB(lines, "INGRESS_WATER")
				if matched && water {
					break
				}
				time.Sleep(50 * time.Millisecond)
			}
			if !matched || !water {
				t.Errorf("%s %s: released named cod=%t water=%t", leg.name, mode, matched, water)
			}
		}
		// The creative main-hand source still holds the ingressed bucket.
		// Copy it to a real dispenser before triggering a single dispense.
		for _, cmd := range []string{
			"kill @e[type=minecraft:cod]",
			"setblock 31 -60 34 minecraft:air",
			"setblock 32 -60 33 minecraft:air",
			"setblock 31 -60 33 minecraft:dispenser[facing=east]",
			"item replace block 31 -60 33 container.0 from entity @s weapon.mainhand",
			"execute if items entity @s weapon.mainhand minecraft:cod_bucket if items block 31 -60 33 container.0 minecraft:cod_bucket run say INGRESS_DISPENSER_READY",
			"say INGRESS_DISPENSER_SETUP",
		} {
			sendCommand(t, pw, cmd)
		}
		if !structureSaidBB(waitForExactSayBB(t, sink, "INGRESS_DISPENSER_SETUP", 10*time.Second), "INGRESS_DISPENSER_READY") {
			t.Fatalf("%s: named bucket was not copied into the dispenser", leg.name)
		}
		sendCommand(t, pw, "setblock 31 -60 34 minecraft:redstone_block")
		sendCommand(t, pw, "tick step 8")
		matched, water, empty := false, false, false
		deadline := time.Now().Add(10 * time.Second)
		for serial := 0; time.Now().Before(deadline); serial++ {
			sendCommand(t, pw, `execute if entity @e[type=minecraft:cod,nbt={CustomName:{text:"123",color:"blue",bold:1b},Health:2.0f,NoAI:1b,Silent:1b}] run say INGRESS_DISPENSED`)
			sendCommand(t, pw, "execute if block 32 -60 33 minecraft:water run say INGRESS_DISPENSER_WATER")
			sendCommand(t, pw, "execute if items block 31 -60 33 container.0 minecraft:bucket run say INGRESS_DISPENSER_EMPTY")
			marker := fmt.Sprintf("INGRESS_DISPENSER_CHECK_%d", serial)
			sendCommand(t, pw, "say "+marker)
			lines := waitForExactSayBB(t, sink, marker, 10*time.Second)
			matched = structureSaidBB(lines, "INGRESS_DISPENSED")
			water = structureSaidBB(lines, "INGRESS_DISPENSER_WATER")
			empty = structureSaidBB(lines, "INGRESS_DISPENSER_EMPTY")
			if matched && water && empty {
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
		if !matched || !water || !empty {
			t.Errorf("%s dispenser: named cod=%t water=%t empty bucket=%t", leg.name, matched, water, empty)
		}
		checkSalmonBucketSizeIngress(t, leg.name, sink, pw)
		checkSalmonBucketSizeDispenser(t, leg.name, sink, pw)
		checkAxolotlBucketVariantIngress(t, leg.name, sink, pw)
		checkTropicalBucketComponentsIngress(t, leg.name, sink, pw)
		c.Close()
	}
}

// checkTropicalBucketComponentsIngress checks independently present components
// as well as a complete variant, then releases the retained named stack.
func checkTropicalBucketComponentsIngress(t *testing.T, leg string, sink *chatSink, pw *protocol.Writer) {
	t.Helper()
	bucketID, _ := world.ItemID("tropical_fish_bucket")
	wantName := map[string]any{"text": "Tide", "color": "blue"}
	wantData := map[string]any{"Health": float32(2), "NoAI": int8(1), "Silent": int8(1)}
	keys := [3]string{"pattern", "base_color", "pattern_color"}
	missingNonzero := false
	for _, tc := range []struct {
		name    string
		values  [3]string
		wire    [3]int32
		variant int32
	}{
		{"defaults", [3]string{"kob", "white", "white"}, [3]int32{0, 0, 0}, 0},
		{"complete", [3]string{"clayfish", "red", "blue"}, [3]int32{0x501, 14, 11}, 0x0b0e0501},
		{"pattern", [3]string{"clayfish", "", ""}, [3]int32{0x501, 0, 0}, 0x501},
		{"base", [3]string{"", "red", ""}, [3]int32{0, 14, 0}, 0x0e0000},
		{"pattern color", [3]string{"", "", "blue"}, [3]int32{0, 0, 11}, 0x0b000000},
	} {
		for _, mode := range []string{"command", "creative"} {
			label := tc.name + " " + mode
			for _, cmd := range []string{"kill @e[type=minecraft:tropical_fish]", "clear @s", "setblock 31 -60 32 minecraft:air", "say TROP_SETUP"} {
				sendCommand(t, pw, cmd)
			}
			waitForExactSayBB(t, sink, "TROP_SETUP", 10*time.Second)
			slot, hand := int16(36), int32(0)
			parts := []string{`custom_name={text:"Tide",color:"blue"}`, `bucket_entity_data={Health:2.0f,NoAI:1b,Silent:1b}`}
			for i, value := range tc.values {
				if value != "" {
					parts = append(parts, fmt.Sprintf(`minecraft:tropical_fish/%s="%s"`, keys[i], value))
				}
			}
			if mode == "command" {
				sendCommand(t, pw, "item replace entity @s weapon.mainhand with minecraft:tropical_fish_bucket["+strings.Join(parts, ",")+"]")
			} else {
				var body protocol.Buffer
				body.Short(36)
				body.VarInt(1)
				body.VarInt(bucketID)
				body.VarInt(int32(len(parts)))
				body.VarInt(0)
				for _, field := range []struct {
					id    int32
					value any
				}{{6, wantName}, {59, wantData}} {
					var payload protocol.Buffer
					if err := nbt.WriteUnnamed(&payload, field.value); err != nil {
						t.Fatal(err)
					}
					body.VarInt(field.id)
					body.VarInt(int32(payload.Len()))
					body.Raw(payload.Bytes())
				}
				for i, value := range tc.values {
					if value == "" {
						continue
					}
					var payload protocol.Buffer
					payload.VarInt(tc.wire[i])
					body.VarInt(int32(89 + i))
					body.VarInt(int32(payload.Len()))
					body.Raw(payload.Bytes())
				}
				if err := pw.WritePacket(server.IDPlayCreativeSlotSB, body.Bytes()); err != nil {
					t.Fatal(err)
				}
				var stats protocol.Buffer
				stats.VarInt(1)
				if err := pw.WritePacket(server.IDPlayClientStatusSB, stats.Bytes()); err != nil {
					t.Fatal(err)
				}
				receipt := false
				deadline := time.Now().Add(10 * time.Second)
				for !receipt && time.Now().Before(deadline) {
					for _, line := range sink.take() {
						if strings.HasPrefix(line, fmt.Sprintf("%#x:", server.LatestVersion().IDs.PlayAwardStats)) {
							receipt = true
						}
					}
					if !receipt {
						time.Sleep(20 * time.Millisecond)
					}
				}
				if !receipt {
					t.Fatalf("%s %s: missing creative owner receipt", leg, label)
				}
				slot, hand = 45, 1
				sendCommand(t, pw, "item replace entity @s weapon.offhand from entity @s weapon.mainhand")
			}
			sendCommand(t, pw, "say TROP_SLOT")
			lines := waitForExactSayBB(t, sink, "TROP_SLOT", 10*time.Second)
			found := false
			for _, line := range lines {
				got, ok, err := bucketNamePacket(line, slot, bucketID)
				if err != nil {
					t.Fatalf("%s %s: slot decode: %v", leg, label, err)
				}
				if ok {
					found = true
					if !got.hasName || !reflect.DeepEqual(got.name, wantName) || !reflect.DeepEqual(got.data, wantData) {
						t.Errorf("%s %s: slot name/data=%+v", leg, label, got)
					}
					for i, value := range tc.values {
						if got.hasTropical[i] != (value != "") || (got.hasTropical[i] && got.tropical[i] != tc.wire[i]) {
							t.Errorf("%s %s: component %s=%d present=%t", leg, label, keys[i], got.tropical[i], got.hasTropical[i])
						}
					}
				}
			}
			if !found {
				t.Errorf("%s %s: no tropical bucket slot receipt", leg, label)
				continue
			}
			sendUseItemAim(t, pw, hand, 16000+tc.variant, 0, 90)
			matched, water := false, false
			deadline := time.Now().Add(10 * time.Second)
			for time.Now().Before(deadline) {
				sendCommand(t, pw, `execute if entity @e[type=minecraft:tropical_fish,nbt={CustomName:{text:"Tide",color:"blue"},Health:2.0f,NoAI:1b,Silent:1b}] run say TROP_RELEASE`)
				sendCommand(t, pw, "execute if block 31 -60 32 minecraft:water run say TROP_WATER")
				sendCommand(t, pw, "say TROP_CHECK")
				lines = waitForExactSayBB(t, sink, "TROP_CHECK", 10*time.Second)
				matched, water = structureSaidBB(lines, "TROP_RELEASE"), structureSaidBB(lines, "TROP_WATER")
				if matched && water {
					break
				}
				time.Sleep(50 * time.Millisecond)
			}
			if !matched || !water {
				t.Errorf("%s %s: released named tropical fish=%t water=%t", leg, label, matched, water)
				continue
			}
			sendCommand(t, pw, "data get entity @e[type=minecraft:tropical_fish,limit=1] Variant")
			sendCommand(t, pw, "say TROP_VARIANT")
			lines = waitForExactSayBB(t, sink, "TROP_VARIANT", 10*time.Second)
			variant, observed := int64(0), false
			for _, line := range lines {
				key, args, ok := componentArgs(line)
				if !ok || key != "commands.data.entity.query" || len(args) != 2 {
					continue
				}
				var err error
				variant, err = strconv.ParseInt(mobKBComponentTextBB(args[1]), 10, 32)
				if err != nil {
					t.Fatalf("%s %s: invalid released variant: %v", leg, label, err)
				}
				observed = true
			}
			if !observed {
				t.Fatalf("%s %s: missing released variant query", leg, label)
			}
			observedParts := [3]int32{int32(variant) & 0xffff, int32(variant) >> 16 & 0xff, int32(variant) >> 24 & 0xff}
			if observedParts[0]&0xff > 1 || observedParts[0]>>8 > 5 || observedParts[1] > 15 || observedParts[2] > 15 {
				t.Errorf("%s %s: released invalid variant %#x", leg, label, variant)
			}
			for i, value := range tc.values {
				if value != "" && observedParts[i] != tc.wire[i] {
					t.Errorf("%s %s: released %s=%d, want %d", leg, label, keys[i], observedParts[i], tc.wire[i])
				}
				if value == "" && observedParts[i] != 0 {
					missingNonzero = true
				}
			}
			t.Logf("%s %s: slot=%t release=%t water=%t variant=%#x", leg, label, found, matched, water, variant)
		}
	}
	// Across six independently spawned partial variants, a nonzero omitted
	// field distinguishes randomized initialization from a fixed-zero default.
	// This is not a distribution test.
	if !missingNonzero {
		t.Errorf("%s: every omitted tropical component initialized to zero", leg)
	}
}

// checkAxolotlBucketVariantIngress includes an explicit default and verifies
// the retained item before releasing it from each hand.
func checkAxolotlBucketVariantIngress(t *testing.T, leg string, sink *chatSink, pw *protocol.Writer) {
	t.Helper()
	bucketID, _ := world.ItemID("axolotl_bucket")
	wantName := map[string]any{"text": "Tide", "color": "blue"}
	wantData := map[string]any{"Health": float32(2), "NoAI": int8(1), "Silent": int8(1)}
	for _, variant := range []struct {
		id   int32
		name string
	}{{0, "lucy"}, {4, "blue"}} {
		for _, mode := range []string{"command", "creative"} {
			label := variant.name + " " + mode
			for _, cmd := range []string{"kill @e[type=minecraft:axolotl]", "clear @s", "setblock 31 -60 32 minecraft:air", "say AXO_SETUP"} {
				sendCommand(t, pw, cmd)
			}
			waitForExactSayBB(t, sink, "AXO_SETUP", 10*time.Second)
			slot, hand := int16(36), int32(0)
			if mode == "command" {
				sendCommand(t, pw, fmt.Sprintf(`item replace entity @s weapon.mainhand with minecraft:axolotl_bucket[minecraft:axolotl/variant="%s",custom_name={text:"Tide",color:"blue"},bucket_entity_data={Health:2.0f,NoAI:1b,Silent:1b}]`, variant.name))
			} else {
				var body protocol.Buffer
				body.Short(36)
				body.VarInt(1)
				body.VarInt(bucketID)
				body.VarInt(3)
				body.VarInt(0)
				for _, field := range []struct {
					id    int32
					value any
				}{{6, wantName}, {59, wantData}} {
					var payload protocol.Buffer
					if err := nbt.WriteUnnamed(&payload, field.value); err != nil {
						t.Fatal(err)
					}
					body.VarInt(field.id)
					body.VarInt(int32(payload.Len()))
					body.Raw(payload.Bytes())
				}
				body.VarInt(105)
				body.VarInt(1)
				body.VarInt(variant.id)
				if err := pw.WritePacket(server.IDPlayCreativeSlotSB, body.Bytes()); err != nil {
					t.Fatal(err)
				}
				var stats protocol.Buffer
				stats.VarInt(1)
				if err := pw.WritePacket(server.IDPlayClientStatusSB, stats.Bytes()); err != nil {
					t.Fatal(err)
				}
				receipt := false
				deadline := time.Now().Add(10 * time.Second)
				for !receipt && time.Now().Before(deadline) {
					for _, line := range sink.take() {
						if strings.HasPrefix(line, fmt.Sprintf("%#x:", server.LatestVersion().IDs.PlayAwardStats)) {
							receipt = true
						}
					}
					if !receipt {
						time.Sleep(20 * time.Millisecond)
					}
				}
				if !receipt {
					t.Fatalf("%s %s: missing creative owner receipt", leg, label)
				}
				slot, hand = 45, 1
				sendCommand(t, pw, "item replace entity @s weapon.offhand from entity @s weapon.mainhand")
			}
			sendCommand(t, pw, "say AXO_SLOT")
			lines := waitForExactSayBB(t, sink, "AXO_SLOT", 10*time.Second)
			found := false
			for _, line := range lines {
				got, ok, err := bucketNamePacket(line, slot, bucketID)
				if err != nil {
					t.Fatalf("%s %s: slot decode: %v", leg, label, err)
				}
				if ok {
					found = true
					if !got.hasName || !reflect.DeepEqual(got.name, wantName) || !reflect.DeepEqual(got.data, wantData) || !got.hasAxolotlVariant || got.axolotlVariant != variant.id {
						t.Errorf("%s %s: slot=%+v", leg, label, got)
					}
				}
			}
			if !found {
				t.Errorf("%s %s: no axolotl bucket slot receipt", leg, label)
				continue
			}
			sendCommand(t, pw, fmt.Sprintf(`execute if entity @s[nbt={SelectedItem:{id:"minecraft:axolotl_bucket",components:{"minecraft:axolotl/variant":"%s","minecraft:custom_name":{text:"Tide",color:"blue"},"minecraft:bucket_entity_data":{Health:2.0f,NoAI:1b,Silent:1b}}}}] run say AXO_SELECTED_MATCH`, variant.name))
			sendCommand(t, pw, "say AXO_SELECTED")
			if !structureSaidBB(waitForExactSayBB(t, sink, "AXO_SELECTED", 10*time.Second), "AXO_SELECTED_MATCH") {
				t.Errorf("%s %s: retained selected item did not match", leg, label)
			}
			sendUseItemAim(t, pw, hand, 15000+variant.id, 0, 90)
			matched, water := false, false
			deadline := time.Now().Add(10 * time.Second)
			for time.Now().Before(deadline) {
				sendCommand(t, pw, fmt.Sprintf(`execute if entity @e[type=minecraft:axolotl,nbt={Variant:%d,CustomName:{text:"Tide",color:"blue"},Health:2.0f,NoAI:1b,Silent:1b}] run say AXO_RELEASE`, variant.id))
				sendCommand(t, pw, "execute if block 31 -60 32 minecraft:water run say AXO_WATER")
				sendCommand(t, pw, "say AXO_CHECK")
				lines = waitForExactSayBB(t, sink, "AXO_CHECK", 10*time.Second)
				matched, water = structureSaidBB(lines, "AXO_RELEASE"), structureSaidBB(lines, "AXO_WATER")
				if matched && water {
					break
				}
				time.Sleep(50 * time.Millisecond)
			}
			if !matched || !water {
				t.Errorf("%s %s: released named axolotl=%t water=%t", leg, label, matched, water)
			}
			t.Logf("%s %s: slot=%t release=%t water=%t", leg, label, found, matched, water)
		}
	}
}

// checkSalmonBucketSizeIngress checks explicit sizes alongside a structured
// name and bucket data. Creative ingress is followed by an owner receipt
// before copying the retained stack to the offhand.
func checkSalmonBucketSizeIngress(t *testing.T, leg string, sink *chatSink, pw *protocol.Writer) {
	t.Helper()
	bucketID, _ := world.ItemID("salmon_bucket")
	wantName := map[string]any{"text": "Tide", "color": "blue"}
	wantData := map[string]any{"Health": float32(2), "NoAI": int8(1), "Silent": int8(1)}
	for sizeID, size := range []string{"small", "medium", "large"} {
		for _, mode := range []string{"command", "creative"} {
			label := size + " " + mode
			for _, cmd := range []string{"kill @e[type=minecraft:salmon]", "clear @s", "setblock 31 -60 32 minecraft:air", "say SALMON_SETUP"} {
				sendCommand(t, pw, cmd)
			}
			waitForExactSayBB(t, sink, "SALMON_SETUP", 10*time.Second)
			slot, hand := int16(36), int32(0)
			if mode == "command" {
				sendCommand(t, pw, fmt.Sprintf(`item replace entity @s weapon.mainhand with minecraft:salmon_bucket[minecraft:salmon/size="%s",custom_name={text:"Tide",color:"blue"},bucket_entity_data={Health:2.0f,NoAI:1b,Silent:1b}]`, size))
			} else {
				var body protocol.Buffer
				body.Short(36)
				body.VarInt(1)
				body.VarInt(bucketID)
				body.VarInt(3)
				body.VarInt(0)
				for _, field := range []struct {
					id    int32
					value any
				}{{6, wantName}, {59, wantData}} {
					var payload protocol.Buffer
					if err := nbt.WriteUnnamed(&payload, field.value); err != nil {
						t.Fatal(err)
					}
					body.VarInt(field.id)
					body.VarInt(int32(payload.Len()))
					body.Raw(payload.Bytes())
				}
				body.VarInt(87)
				body.VarInt(1)
				body.VarInt(int32(sizeID))
				if err := pw.WritePacket(server.IDPlayCreativeSlotSB, body.Bytes()); err != nil {
					t.Fatal(err)
				}
				var stats protocol.Buffer
				stats.VarInt(1)
				if err := pw.WritePacket(server.IDPlayClientStatusSB, stats.Bytes()); err != nil {
					t.Fatal(err)
				}
				receipt := false
				deadline := time.Now().Add(10 * time.Second)
				for !receipt && time.Now().Before(deadline) {
					for _, line := range sink.take() {
						if strings.HasPrefix(line, fmt.Sprintf("%#x:", server.LatestVersion().IDs.PlayAwardStats)) {
							receipt = true
						}
					}
					if !receipt {
						time.Sleep(20 * time.Millisecond)
					}
				}
				if !receipt {
					t.Fatalf("%s %s: missing creative owner receipt", leg, label)
				}
				slot, hand = 45, 1
				sendCommand(t, pw, "item replace entity @s weapon.offhand from entity @s weapon.mainhand")
			}
			sendCommand(t, pw, "say SALMON_SLOT")
			lines := waitForExactSayBB(t, sink, "SALMON_SLOT", 10*time.Second)
			found := false
			for _, line := range lines {
				got, ok, err := bucketNamePacket(line, slot, bucketID)
				if err != nil {
					t.Fatalf("%s %s: slot decode: %v", leg, label, err)
				}
				if ok {
					found = true
					if !got.hasName || !reflect.DeepEqual(got.name, wantName) || !reflect.DeepEqual(got.data, wantData) || !got.hasSalmonSize || got.salmonSize != int32(sizeID) {
						t.Errorf("%s %s: slot=%+v", leg, label, got)
					}
				}
			}
			if !found {
				t.Errorf("%s %s: no salmon bucket slot receipt", leg, label)
				continue
			}
			otherSize := []string{"medium", "large", "small"}[sizeID]
			sendCommand(t, pw, `execute if entity @s[nbt={SelectedItem:{id:"minecraft:salmon_bucket"}}] run say SALMON_SELECTED_ITEM`)
			sendCommand(t, pw, fmt.Sprintf(`execute if entity @s[nbt={SelectedItem:{id:"minecraft:salmon_bucket",components:{"minecraft:salmon/size":"%s","minecraft:custom_name":{text:"Tide",color:"blue"},"minecraft:bucket_entity_data":{Health:2.0f,NoAI:1b,Silent:1b}}}}] run say SALMON_SELECTED_MATCH`, size))
			sendCommand(t, pw, fmt.Sprintf(`execute if entity @s[nbt={SelectedItem:{components:{"minecraft:salmon/size":"%s"}}}] run say SALMON_SELECTED_OTHER`, otherSize))
			sendCommand(t, pw, "say SALMON_SELECTED")
			selected := waitForExactSayBB(t, sink, "SALMON_SELECTED", 10*time.Second)
			present := structureSaidBB(selected, "SALMON_SELECTED_ITEM")
			matches := structureSaidBB(selected, "SALMON_SELECTED_MATCH")
			wrong := structureSaidBB(selected, "SALMON_SELECTED_OTHER")
			if !present || !matches || wrong {
				t.Errorf("%s %s: selected item present=%t matches=%t other size=%t", leg, label, present, matches, wrong)
			}
			sendUseItemAim(t, pw, hand, int32(7000+sizeID), 0, 90)
			matched, water := false, false
			deadline := time.Now().Add(10 * time.Second)
			for time.Now().Before(deadline) {
				sendCommand(t, pw, fmt.Sprintf(`execute if entity @e[type=minecraft:salmon,nbt={type:"%s",CustomName:{text:"Tide",color:"blue"},Health:2.0f,NoAI:1b,Silent:1b}] run say SALMON_RELEASE`, size))
				sendCommand(t, pw, "execute if block 31 -60 32 minecraft:water run say SALMON_WATER")
				sendCommand(t, pw, "say SALMON_CHECK")
				lines = waitForExactSayBB(t, sink, "SALMON_CHECK", 10*time.Second)
				matched, water = structureSaidBB(lines, "SALMON_RELEASE"), structureSaidBB(lines, "SALMON_WATER")
				if matched && water {
					break
				}
				time.Sleep(50 * time.Millisecond)
			}
			if !matched || !water {
				t.Errorf("%s %s: released named salmon=%t water=%t", leg, label, matched, water)
			}
			t.Logf("%s %s: slot found=%t release=%t water=%t", leg, label, found, matched, water)
		}
	}
}

// checkSalmonBucketSizeDispenser verifies that a dispenser consumes a
// structured, size-bearing bucket and releases the corresponding salmon.
func checkSalmonBucketSizeDispenser(t *testing.T, leg string, sink *chatSink, pw *protocol.Writer) {
	t.Helper()
	salmonType, _ := server.EntityTypeID("salmon")
	for sizeID, size := range []string{"small", "medium", "large"} {
		for _, cmd := range []string{
			"kill @e[type=minecraft:salmon]",
			// Remove water left by the earlier player-use and dispenser
			// probes before scheduling this independent activation.
			"fill 29 -60 29 35 -58 36 minecraft:air",
			"setblock 31 -60 33 minecraft:dispenser[facing=east]",
			fmt.Sprintf(`item replace block 31 -60 33 container.0 with minecraft:salmon_bucket[minecraft:salmon/size="%s",custom_name={text:"Tide",color:"blue"},bucket_entity_data={Health:2.0f,NoAI:1b,Silent:1b}]`, size),
			"execute if items block 31 -60 33 container.0 minecraft:salmon_bucket run say SALMON_DISPENSER_READY",
			"execute if block 32 -60 33 minecraft:air run say SALMON_DISPENSER_AIR",
			"say SALMON_DISPENSER_SETUP",
		} {
			sendCommand(t, pw, cmd)
		}
		setup := waitForExactSayBB(t, sink, "SALMON_DISPENSER_SETUP", 10*time.Second)
		if !structureSaidBB(setup, "SALMON_DISPENSER_READY") || !structureSaidBB(setup, "SALMON_DISPENSER_AIR") {
			t.Fatalf("%s %s: dispenser bucket or empty mouth not established", leg, size)
		}
		var query protocol.Buffer
		tx := int32(12000 + sizeID)
		query.VarInt(tx)
		query.Position(31, -60, 33)
		if err := pw.WritePacket(server.IDPlayBlockEntityTagQuerySB, query.Bytes()); err != nil {
			t.Fatal(err)
		}
		root := bucketNameReadTag(t, sink, tx)
		items, ok := root["Items"].(nbt.List)
		if !ok || items.Elem != nbt.TagCompound || len(items.Items) != 1 {
			t.Fatalf("%s %s: dispenser items=%#v", leg, size, root["Items"])
		}
		item, ok := items.Items[0].(map[string]any)
		components, hasComponents := item["components"].(map[string]any)
		if !ok || item["Slot"] != int8(0) || item["id"] != "minecraft:salmon_bucket" || item["count"] != int32(1) || !hasComponents ||
			components["minecraft:salmon/size"] != size ||
			!reflect.DeepEqual(components["minecraft:custom_name"], map[string]any{"text": "Tide", "color": "blue"}) ||
			!reflect.DeepEqual(components["minecraft:bucket_entity_data"], map[string]any{"Health": float32(2), "NoAI": int8(1), "Silent": int8(1)}) {
			t.Fatalf("%s %s: dispenser item=%#v", leg, size, item)
		}
		before := gameTimeOf(t, pw, sink)
		sendCommand(t, pw, "setblock 31 -60 34 minecraft:redstone_block")
		sendCommand(t, pw, "tick step 8")
		matched, water, empty := false, false, false
		completed := false
		var releaseLines []string
		releasedID := int32(-1)
		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) {
			sendCommand(t, pw, fmt.Sprintf(`execute if entity @e[type=minecraft:salmon,nbt={type:"%s",CustomName:{text:"Tide",color:"blue"},Health:2.0f,NoAI:1b,Silent:1b}] run say SALMON_DISPENSED`, size))
			sendCommand(t, pw, "execute if block 32 -60 33 minecraft:water run say SALMON_DISPENSER_WATER")
			sendCommand(t, pw, "execute if items block 31 -60 33 container.0 minecraft:bucket run say SALMON_DISPENSER_EMPTY")
			sendCommand(t, pw, "time query gametime")
			sendCommand(t, pw, "say SALMON_DISPENSER_CHECK")
			lines := waitForExactSayBB(t, sink, "SALMON_DISPENSER_CHECK", 10*time.Second)
			releaseLines = append(releaseLines, lines...)
			releasedID = bucketNameSpawnAt(releaseLines, salmonType, 32.5, -60, 33.5)
			matched = structureSaidBB(lines, "SALMON_DISPENSED")
			water = structureSaidBB(lines, "SALMON_DISPENSER_WATER")
			empty = structureSaidBB(lines, "SALMON_DISPENSER_EMPTY")
			for _, line := range lines {
				key, args, ok := componentArgs(line)
				if !ok || key != "commands.time.query.gametime" || len(args) != 1 {
					continue
				}
				if now, ok := args[0].(int64); ok {
					if now > before+8 {
						t.Fatalf("%s %s: stepped beyond expected game time: %d -> %d", leg, size, before, now)
					}
					completed = now == before+8
				}
			}
			if matched && water && empty && completed && releasedID >= 0 {
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
		if !matched || !water || !empty || !completed || releasedID < 0 {
			t.Errorf("%s %s dispenser: named salmon=%t water=%t empty bucket=%t steps complete=%t spawn id=%d", leg, size, matched, water, empty, completed, releasedID)
			sendCommand(t, pw, `execute if entity @e[type=minecraft:salmon] run say SALMON_ANY`)
			sendCommand(t, pw, `execute if entity @e[type=minecraft:salmon,nbt={CustomName:{text:"Tide",color:"blue"},Health:2.0f,NoAI:1b,Silent:1b}] run say SALMON_DATA_ONLY`)
			sendCommand(t, pw, fmt.Sprintf(`execute if entity @e[type=minecraft:salmon,nbt={type:"%s"}] run say SALMON_TYPE_ONLY`, size))
			sendCommand(t, pw, `execute if entity @e[type=minecraft:salmon,nbt={Health:2.0f}] run say SALMON_HEALTH_ONLY`)
			sendCommand(t, pw, `data get entity @e[type=minecraft:salmon,sort=nearest,limit=1]`)
			sendCommand(t, pw, "say SALMON_DIAG")
			diag := waitForExactSayBB(t, sink, "SALMON_DIAG", 10*time.Second)
			t.Logf("%s %s dispenser: any=%t data=%t type=%t health=%t", leg, size, structureSaidBB(diag, "SALMON_ANY"), structureSaidBB(diag, "SALMON_DATA_ONLY"), structureSaidBB(diag, "SALMON_TYPE_ONLY"), structureSaidBB(diag, "SALMON_HEALTH_ONLY"))
			for _, line := range diag {
				if key, _, ok := componentArgs(line); ok && key == "commands.data.entity.query" {
					t.Logf("%s %s dispenser: salmon data %s", leg, size, chatTextPieces(line))
				}
			}
			for _, line := range releaseLines {
				if strings.HasPrefix(line, fmt.Sprintf("%#x:", server.IDPlaySpawnEntity)) {
					r := protocol.NewPacketReader([]byte(strings.TrimPrefix(line, fmt.Sprintf("%#x:", server.IDPlaySpawnEntity))))
					id, _ := r.VarInt()
					_, _ = r.UUID()
					typ, _ := r.VarInt()
					x, _ := r.Double()
					y, _ := r.Double()
					z, _ := r.Double()
					t.Logf("%s %s dispenser: spawn id=%d type=%d pos=(%g,%g,%g)", leg, size, id, typ, x, y, z)
				}
			}
		} else {
			tag := bucketNameEntityTag(t, pw, sink, releasedID, int32(13000+sizeID))
			if tag["type"] != size || tag["Health"] != float32(2) || tag["NoAI"] != int8(1) || tag["Silent"] != int8(1) ||
				!reflect.DeepEqual(tag["CustomName"], map[string]any{"text": "Tide", "color": "blue"}) {
				t.Errorf("%s %s dispenser: released entity tag=%#v", leg, size, tag)
			}
		}
		t.Logf("%s %s dispenser: released=%t water=%t empty=%t steps complete=%t spawn id=%d", leg, size, matched, water, empty, completed, releasedID)
	}
}

// TestCreativeFullMobBucketParity exercises a catch with every storage
// slot occupied and an empty offhand. The tracked cod's removal, the
// held water bucket, storage sentinels and absence of drops are observed
// independently on both servers.
func TestCreativeFullMobBucketParity(t *testing.T) {
	tg := requireBlackboxFiles(t, map[string]string{"gamemode": "creative"}, map[string]string{
		"ops.json": opsJSONFor("FullBucket"),
	}, func(s *server.Server) { s.GameMode = server.GameModeCreative })
	defer tg.cleanup()
	codType, _ := server.EntityTypeID("cod")

	run := func(leg, addr string) {
		c, pr, pw := joinPlayBlackbox(t, addr, "FullBucket")
		defer c.Close()
		sink := newChatSinkTP(pr, pw)
		sink.setCaptureLimit(1 << 16)
		for _, cmd := range []string{
			"gamerule doMobSpawning false",
			"tick freeze",
			"tp @s 31.5 -60 32.5 90 0",
			"clear @s",
			"item replace entity @s weapon.mainhand with minecraft:water_bucket",
			"setblock 32 -60 32 minecraft:water",
		} {
			sendCommand(t, pw, cmd)
		}
		// Prove the later absent-equipment query can see an occupied
		// offhand before clearing it for the actual pickup.
		sendCommand(t, pw, "item replace entity @s weapon.offhand with minecraft:stone")
		sendCommand(t, pw, "execute if items entity @s weapon.offhand minecraft:stone if data entity @s equipment.offhand run say FULL_OFFHAND_PRESENT")
		sendCommand(t, pw, "say FULL_OFFHAND_CHECK")
		if !structureSaidBB(waitForExactSayBB(t, sink, "FULL_OFFHAND_CHECK", 10*time.Second), "FULL_OFFHAND_PRESENT") {
			t.Fatalf("%s: offhand equipment positive control failed", leg)
		}
		sendCommand(t, pw, "item replace entity @s weapon.offhand with minecraft:air")
		for i := 1; i < 9; i++ {
			sendCommand(t, pw, fmt.Sprintf("item replace entity @s hotbar.%d with minecraft:stone 64", i))
		}
		for i := 0; i < 27; i++ {
			sendCommand(t, pw, fmt.Sprintf("item replace entity @s inventory.%d with minecraft:stone 64", i))
		}
		sendCommand(t, pw, "say FULL_MOVE_SETUP")
		waitForExactSayBB(t, sink, "FULL_MOVE_SETUP", 20*time.Second)
		if err := sendMovePosRotPitch(pw, 31.5, -60, 32.5, 90, 0); err != nil {
			t.Fatal(err)
		}
		positioned := false
		deadline := time.Now().Add(10 * time.Second)
		for serial := 0; !positioned && time.Now().Before(deadline); serial++ {
			sendCommand(t, pw, `execute if entity @s[nbt={Pos:[31.5d,-60.0d,32.5d]}] run say FULL_ACTOR_POSITION`)
			marker := fmt.Sprintf("FULL_POSITION_%d", serial)
			sendCommand(t, pw, "say "+marker)
			positioned = structureSaidBB(waitForExactSayBB(t, sink, marker, 10*time.Second), "FULL_ACTOR_POSITION")
		}
		if !positioned {
			t.Fatalf("%s: player did not reach the pickup position", leg)
		}
		sendCommand(t, pw, `summon minecraft:cod 32.1 -60 32.5 {NoAI:1b,NoGravity:1b,Tags:["full_bucket"]}`)
		sendCommand(t, pw, "tick step 1")
		sendCommand(t, pw, "say FULL_BUCKET_SETUP")
		lines := waitForExactSayBB(t, sink, "FULL_BUCKET_SETUP", 20*time.Second)
		eid := bucketNameSpawnID(lines, codType, 32.1)
		deadline = time.Now().Add(10 * time.Second)
		for eid < 0 && time.Now().Before(deadline) {
			lines = append(lines, sink.take()...)
			eid = bucketNameSpawnID(lines, codType, 32.1)
			time.Sleep(20 * time.Millisecond)
		}
		if eid < 0 {
			t.Fatalf("%s: cod did not pair", leg)
		}
		var tracking []string
		recordTracking := func(phase string, lines []string) bool {
			removed := false
			for _, line := range lines {
				if strings.HasPrefix(line, "0x1:") {
					r := protocol.NewPacketReader([]byte(strings.TrimPrefix(line, "0x1:")))
					if id, err := r.VarInt(); err == nil && id == eid {
						tracking = append(tracking, phase+":spawn")
					}
				} else if strings.HasPrefix(line, "0x4d:") {
					r := protocol.NewPacketReader([]byte(strings.TrimPrefix(line, "0x4d:")))
					count, err := r.VarInt()
					if err != nil {
						t.Fatalf("%s: malformed remove_entities: %v", leg, err)
					}
					for i := int32(0); i < count; i++ {
						id, err := r.VarInt()
						if err != nil {
							t.Fatalf("%s: malformed removed entity: %v", leg, err)
						}
						if id == eid {
							tracking = append(tracking, phase+":remove")
							removed = true
						}
					}
				}
			}
			return removed
		}
		recordTracking("setup", lines)

		checkInventory := func(phase string) {
			for i := 1; i < 9; i++ {
				sendCommand(t, pw, fmt.Sprintf("execute if items entity @s hotbar.%d minecraft:stone[count=64] run say FULL_HOT_%d", i, i))
			}
			for i := 0; i < 27; i++ {
				sendCommand(t, pw, fmt.Sprintf("execute if items entity @s inventory.%d minecraft:stone[count=64] run say FULL_INV_%d", i, i))
			}
			sendCommand(t, pw, "execute if items entity @s weapon.mainhand minecraft:water_bucket unless data entity @s equipment.offhand run say FULL_HANDS")
			end := "FULL_INVENTORY_" + phase
			sendCommand(t, pw, "say "+end)
			captured := waitForExactSayBB(t, sink, end, 20*time.Second)
			recordTracking("inventory_"+phase, captured)
			for i := 1; i < 9; i++ {
				if !structureSaidBB(captured, fmt.Sprintf("FULL_HOT_%d", i)) {
					t.Errorf("%s %s: hotbar.%d is not 64 stone", leg, phase, i)
				}
			}
			for i := 0; i < 27; i++ {
				if !structureSaidBB(captured, fmt.Sprintf("FULL_INV_%d", i)) {
					t.Errorf("%s %s: inventory.%d is not 64 stone", leg, phase, i)
				}
			}
			if !structureSaidBB(captured, "FULL_HANDS") {
				t.Errorf("%s %s: expected water bucket in main hand and empty offhand", leg, phase)
			}
		}
		checkInventory("BEFORE")
		sendCommand(t, pw, `execute if entity @s[nbt={Pos:[31.5d,-60.0d,32.5d]}] if entity @e[type=minecraft:cod,tag=full_bucket] if block 32 -60 32 minecraft:water unless entity @e[type=minecraft:item,distance=..8] run say FULL_SOURCE`)
		sendCommand(t, pw, "say FULL_SOURCE_END")
		source := waitForExactSayBB(t, sink, "FULL_SOURCE_END", 10*time.Second)
		recordTracking("source", source)
		if !structureSaidBB(source, "FULL_SOURCE") {
			t.Fatalf("%s: player position, water, source cod or empty drop area not established", leg)
		}
		if len(tracking) == 0 || !strings.HasSuffix(tracking[len(tracking)-1], ":spawn") {
			t.Fatalf("%s: cod was not tracked at interaction: %v", leg, tracking)
		}
		var interact protocol.Buffer
		interact.VarInt(eid)
		interact.VarInt(0)
		interact.Raw([]byte{0xf9, 0xff, 0x5f, 0xff, 0x2b, 0x81})
		interact.Bool(false)
		if err := pw.WritePacket(server.IDPlayInteractSB, interact.Bytes()); err != nil {
			t.Fatal(err)
		}

		removed, absent, noDrops, stepped := false, false, false, false
		deadline = time.Now().Add(5 * time.Second)
		for serial := 0; time.Now().Before(deadline); serial++ {
			sendCommand(t, pw, "execute unless entity @e[type=minecraft:cod,tag=full_bucket] run say FULL_COD_ABSENT")
			sendCommand(t, pw, "execute unless entity @e[type=minecraft:item,distance=..8] run say FULL_NO_DROPS")
			marker := fmt.Sprintf("FULL_RESULT_%d", serial)
			sendCommand(t, pw, "say "+marker)
			captured := waitForExactSayBB(t, sink, marker, 10*time.Second)
			removed = recordTracking("result", captured) || removed
			absent = structureSaidBB(captured, "FULL_COD_ABSENT")
			noDrops = structureSaidBB(captured, "FULL_NO_DROPS")
			// The frozen tracker may defer removal until its next tick.
			// Keep capturing across that step once the catch has applied.
			if absent && !stepped {
				sendCommand(t, pw, "tick step 1")
				stepped = true
			}
			if removed && absent && noDrops && stepped {
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
		checkInventory("AFTER")
		t.Logf("%s: target removed packet=%t, absent=%t, no drops=%t", leg, removed, absent, noDrops)
		if !removed || !absent || !noDrops {
			t.Errorf("%s: expected removal of caught cod without a dropped item; tracking=%v", leg, tracking)
		}
	}
	for _, leg := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		run(leg.name, leg.addr)
	}
}

// TestCreativeDuplicateNamedMobBucketParity observes whether a fresh catch
// is inserted when a matching or different named bucket already exists.
func TestCreativeDuplicateNamedMobBucketParity(t *testing.T) {
	tg := requireBlackboxFiles(t, map[string]string{"gamemode": "creative"}, map[string]string{
		"ops.json": opsJSONFor("DupBucket"),
	}, func(s *server.Server) { s.GameMode = server.GameModeCreative })
	defer tg.cleanup()
	codType, _ := server.EntityTypeID("cod")
	bucketID, _ := world.ItemID("cod_bucket")
	name := map[string]any{"text": "Coral", "color": "blue"}
	data := map[string]any{"Health": float32(2), "NoAI": int8(1), "Silent": int8(1), "NoGravity": int8(1)}
	cases := []struct {
		label, source, existing string
		originalName            any
		originalData            map[string]any
		newSlot                 int16
	}{
		{"identical hotbar", "hotbar.1", `{text:"Coral",color:"blue"},bucket_entity_data={Health:2.0f,NoAI:1b,Silent:1b,NoGravity:1b}`, name, data, 38},
		{"different name", "hotbar.1", `{text:"Coral",color:"red"},bucket_entity_data={Health:2.0f,NoAI:1b,Silent:1b,NoGravity:1b}`, map[string]any{"text": "Coral", "color": "red"}, data, 38},
		{"different health", "hotbar.1", `{text:"Coral",color:"blue"},bucket_entity_data={Health:3.0f,NoAI:1b,Silent:1b,NoGravity:1b}`, name, map[string]any{"Health": float32(3), "NoAI": int8(1), "Silent": int8(1), "NoGravity": int8(1)}, 38},
		{"identical offhand", "weapon.offhand", `{text:"Coral",color:"blue"},bucket_entity_data={Health:2.0f,NoAI:1b,Silent:1b,NoGravity:1b}`, name, data, 37},
	}
	for _, leg := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		c, pr, pw := joinPlayBlackbox(t, leg.addr, "DupBucket")
		opening := awaitPlayReadyBlackbox(t, leg.name, c, pr, pw)
		var arenaChunks [2]bool
		noteChunk := func(data []byte) {
			r := protocol.NewPacketReader(data)
			x, ex := r.Int()
			z, ez := r.Int()
			if ex != nil || ez != nil {
				t.Fatalf("%s: truncated duplicate-bucket arena chunk", leg.name)
			}
			if z == 2 && (x == 1 || x == 2) {
				arenaChunks[x-1] = true
			}
		}
		for _, packet := range opening {
			if packet.ID == server.IDPlayChunkData {
				noteChunk(packet.Data)
			}
		}
		sink := newChatSinkTP(pr, pw)
		sink.setCaptureLimit(1 << 16)
		for _, cmd := range []string{"gamerule doMobSpawning false", "tick freeze", "tp @s 31.5 -60 32.5 90 0", "say DUP_POSITION"} {
			sendCommand(t, pw, cmd)
		}
		for _, line := range waitForExactSayBB(t, sink, "DUP_POSITION", 20*time.Second) {
			if strings.HasPrefix(line, fmt.Sprintf("%#x:", server.IDPlayChunkData)) {
				noteChunk([]byte(strings.TrimPrefix(line, fmt.Sprintf("%#x:", server.IDPlayChunkData))))
			}
		}
		if err := sendMovePosRotPitch(pw, 31.5, -60, 32.5, 90, 0); err != nil {
			t.Fatal(err)
		}
		positioned := false
		deadline := time.Now().Add(30 * time.Second)
		for serial := 0; time.Now().Before(deadline) && (!positioned || !arenaChunks[0] || !arenaChunks[1]); serial++ {
			sendCommand(t, pw, `execute if entity @s[nbt={Pos:[31.5d,-60.0d,32.5d]}] run say DUP_ACTOR_POSITION`)
			marker := fmt.Sprintf("DUP_READY_%d", serial)
			sendCommand(t, pw, "say "+marker)
			lines := waitForExactSayBB(t, sink, marker, 10*time.Second)
			positioned = positioned || structureSaidBB(lines, "DUP_ACTOR_POSITION")
			for _, line := range lines {
				if strings.HasPrefix(line, fmt.Sprintf("%#x:", server.IDPlayChunkData)) {
					noteChunk([]byte(strings.TrimPrefix(line, fmt.Sprintf("%#x:", server.IDPlayChunkData))))
				}
			}
		}
		if !positioned || !arenaChunks[0] || !arenaChunks[1] {
			t.Fatalf("%s: duplicate-bucket arena readiness position=%t chunks=%v", leg.name, positioned, arenaChunks)
		}
		for i, tc := range cases {
			for _, cmd := range []string{
				"kill @e[type=minecraft:cod]", "kill @e[type=minecraft:item]", "clear @s",
				"setblock 32 -60 32 minecraft:water",
				"item replace entity @s weapon.mainhand with minecraft:water_bucket",
				"item replace entity @s " + tc.source + " with minecraft:cod_bucket[custom_name=" + tc.existing + "]",
				"item replace entity @s hotbar.3 from entity @s " + tc.source,
				"say DUP_EXISTING",
			} {
				sendCommand(t, pw, cmd)
			}
			lines := waitForExactSayBB(t, sink, "DUP_EXISTING", 20*time.Second)
			assertOriginal := func(lines []string) {
				t.Helper()
				found := false
				for _, line := range lines {
					got, ok, err := bucketNamePacket(line, 39, bucketID)
					if err != nil {
						t.Fatalf("%s %s: original slot: %v", leg.name, tc.label, err)
					}
					if ok && got.hasName && reflect.DeepEqual(got.name, tc.originalName) && reflect.DeepEqual(got.data, tc.originalData) {
						found = true
					}
				}
				if !found {
					t.Fatalf("%s %s: existing bucket name and data were not observed", leg.name, tc.label)
				}
			}
			assertOriginal(lines)
			// The temporary copy is not part of the test inventory.
			sendCommand(t, pw, "item replace entity @s hotbar.3 with minecraft:air")
			x := 32.1 + float64(i)*0.2
			before := gameTimeOf(t, pw, sink)
			sendCommand(t, pw, fmt.Sprintf(`summon minecraft:cod %.1f -60 32.5 {Health:2.0f,NoAI:1b,Silent:1b,NoGravity:1b,CustomName:{text:"Coral",color:"blue"}}`, x))
			sendCommand(t, pw, "tick step 1")
			sendCommand(t, pw, "say DUP_SPAWN")
			lines = waitForExactSayBB(t, sink, "DUP_SPAWN", 20*time.Second)
			eid := bucketNameSpawnID(lines, codType, x)
			deadline = time.Now().Add(10 * time.Second)
			for eid < 0 && time.Now().Before(deadline) {
				lines = append(lines, sink.take()...)
				eid = bucketNameSpawnID(lines, codType, x)
				time.Sleep(20 * time.Millisecond)
			}
			if eid < 0 {
				for _, line := range lines {
					if !strings.HasPrefix(line, fmt.Sprintf("%#x:", server.IDPlaySpawnEntity)) {
						continue
					}
					r := protocol.NewPacketReader([]byte(strings.TrimPrefix(line, fmt.Sprintf("%#x:", server.IDPlaySpawnEntity))))
					id, _ := r.VarInt()
					_, _ = r.UUID()
					typ, _ := r.VarInt()
					px, _ := r.Double()
					py, _ := r.Double()
					pz, _ := r.Double()
					t.Logf("%s %s: observed spawn id=%d type=%d pos=(%g,%g,%g)", leg.name, tc.label, id, typ, px, py, pz)
				}
				t.Fatalf("%s %s: cod did not pair", leg.name, tc.label)
			}
			deadline = time.Now().Add(10 * time.Second)
			for {
				now := gameTimeOf(t, pw, sink)
				if now == before+1 {
					break
				}
				if now > before+1 || time.Now().After(deadline) {
					t.Fatalf("%s %s: expected one completed step, game time %d -> %d", leg.name, tc.label, before, now)
				}
				time.Sleep(20 * time.Millisecond)
			}
			var interact protocol.Buffer
			interact.VarInt(eid)
			interact.VarInt(0)
			interact.Raw([]byte{0xf9, 0xff, 0x5f, 0xff, 0x2b, 0x81})
			interact.Bool(false)
			if err := pw.WritePacket(server.IDPlayInteractSB, interact.Bytes()); err != nil {
				t.Fatal(err)
			}
			found := false
			deadline = time.Now().Add(10 * time.Second)
			for !found && time.Now().Before(deadline) {
				for _, line := range sink.take() {
					got, ok, err := bucketNamePacket(line, tc.newSlot, bucketID)
					if err != nil {
						t.Fatalf("%s %s: new slot: %v", leg.name, tc.label, err)
					}
					if ok && got.hasName && reflect.DeepEqual(got.name, name) && reflect.DeepEqual(got.data, data) {
						found = true
					}
				}
				if !found {
					time.Sleep(20 * time.Millisecond)
				}
			}
			if !found {
				t.Fatalf("%s %s: no fresh named bucket in slot %d", leg.name, tc.label, tc.newSlot)
			}
			sendCommand(t, pw, "execute unless entity @e[type=minecraft:cod] if items entity @s weapon.mainhand minecraft:water_bucket unless entity @e[type=minecraft:item] run say DUP_CAUGHT")
			sendCommand(t, pw, "item replace entity @s hotbar.3 from entity @s "+tc.source)
			sendCommand(t, pw, "say DUP_RESULT")
			lines = waitForExactSayBB(t, sink, "DUP_RESULT", 10*time.Second)
			if !structureSaidBB(lines, "DUP_CAUGHT") {
				t.Errorf("%s %s: cod remained, hand changed or an item dropped", leg.name, tc.label)
			}
			assertOriginal(lines)
		}
		c.Close()
	}
}
