package server

import (
	"bytes"
	"testing"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/world"
)

func TestSignBlockEntityLifecycle(t *testing.T) {
	s := simulationTestServer(t)
	sess := placeSession(t, s, "Signer", 0.5, 0.5, 0.5)
	pos := world.Pos{X: 4, Y: 4, Z: 4}
	sign, _ := world.BlockState("oak_sign")

	s.setBlockAndBroadcast("Signer", pos, sign)
	if _, ok := s.signAt(s.dims[dimOverworld], pos); !ok {
		t.Fatal("sign block entity not created")
	}

	// A sign editor belongs to the player who opened it - the real server
	// answers an update_sign from anyone else with nothing at all - so
	// the test opens the editor the way a player does, standing in front
	// of the sign within reach.
	sess.setPos(4.5, 4.5, 3.5, 0, 0, true)
	seq := int32(0)
	s.handleUseItem(sess, useItemPkt(0, 4, 4, 4, 2, &seq))
	if s.signEditorHolder(s.dims[dimOverworld], pos) != sess {
		t.Fatal("sign editor not opened by the use")
	}

	// Edit the front text.
	var b protocol.Buffer
	b.Position(int32(pos.X), int32(pos.Y), int32(pos.Z))
	b.Bool(true)
	for _, line := range []string{"hello", "sign", "", "world"} {
		b.String(line)
	}
	s.handleUpdateSign(sess, protocol.Packet{ID: IDPlayUpdateSignSB, Data: b.Bytes()})
	st, ok := s.signAt(s.dims[dimOverworld], pos)
	if !ok || st.Front != [4]string{"hello", "sign", "", "world"} {
		t.Fatalf("sign text = %+v", st)
	}

	// Replace with stone: the block entity is retired.
	stone, _ := world.BlockState("stone")
	s.setBlockAndBroadcast("Signer", pos, stone)
	if _, ok := s.signAt(s.dims[dimOverworld], pos); ok {
		t.Fatal("sign block entity survived replacement")
	}
}

func TestSignNBTShape(t *testing.T) {
	raw := signNBT(signText{Front: [4]string{"a", "b", "c", "d"}})
	root, err := nbt.ReadUnnamed(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("sign nbt: %v", err)
	}
	m, ok := root.(map[string]any)
	if !ok {
		t.Fatalf("sign nbt root = %T", root)
	}
	front, ok := m["front_text"].(map[string]any)
	if !ok {
		t.Fatalf("front_text = %T", m["front_text"])
	}
	msgs, ok := front["messages"].(nbt.List)
	if !ok || len(msgs.Items) != 4 {
		t.Fatalf("messages = %+v", front["messages"])
	}
	if msgs.Items[0] != "a" || msgs.Items[3] != "d" {
		t.Fatalf("messages = %v", msgs.Items)
	}
}

func TestUseItemOnSignOpensEditor(t *testing.T) {
	s := simulationTestServer(t)
	c, pr, _ := joinPlay(t, s, "Signer")
	defer c.Close()
	drainJoinBurst(t, pr)
	drainToQuiet(t, pr)

	sess := s.findSessionByName("Signer")
	// The packet-level use gate checks eye->block-AABB reach — stand
	// next to the sign.
	sess.setPos(8.5, -60, 0.5, 0, 0, true)
	pos := world.Pos{X: 8, Y: -61, Z: 0}
	sign, _ := world.BlockState("oak_sign")
	s.setBlockAndBroadcast("Signer", pos, sign)
	drainToQuiet(t, pr)

	seq := int32(4)
	s.handleUseItem(sess, useItemPkt(0, 8, -61, 0, 1, &seq))
	p, err := waitPacket(t, pr, IDPlayOpenSignEditor)
	if err != nil {
		t.Fatal(err)
	}
	r := protocol.NewPacketReader(p.Data)
	x, y, z, err := r.Position()
	if err != nil || x != 8 || y != -61 || z != 0 {
		t.Fatalf("editor pos = %d,%d,%d err %v", x, y, z, err)
	}
	if front, err := r.Bool(); err != nil || !front {
		t.Fatalf("editor front = %v, err %v", front, err)
	}
}

func TestSignBlockEntityItemComponent(t *testing.T) {
	for _, arg := range []string{`{id:"sign",extra:{n:2b}}`, `'{id:"minecraft:sign",extra:{n:2b}}'`} {
		patch, _, ok := parseItemPatch("block_entity_data="+arg, 0)
		if !ok {
			t.Fatalf("rejected %s", arg)
		}
		data := patch.BlockEntityData.compound()
		extra, _ := data["extra"].(map[string]any)
		if patch.BlockEntityData.Type != "minecraft:sign" || data["id"] != nil || extra["n"] != int8(2) {
			t.Fatalf("%s: %#v", arg, data)
		}
		hover, _ := stackHoverComponents(patch)[blockEntityComponent].(map[string]any)
		if hover["id"] != "minecraft:sign" || patch.BlockEntityData.compound()["id"] != nil {
			t.Fatalf("%s hover %#v", arg, hover)
		}
	}
	for _, arg := range []string{"{}", "{id:1}", "{id:unknown}", "{id:sign},!minecraft:block_entity_data", "{id:sign},block_entity_data={id:chest}"} {
		if _, _, ok := parseItemPatch("block_entity_data="+arg, 0); ok {
			t.Errorf("accepted %s", arg)
		}
	}
}

func TestSignPlacementEditorAccess(t *testing.T) {
	s := simulationTestServer(t)
	s.OpsRequired = true
	d := s.dims[dimOverworld]
	sess := placeSession(t, s, "Poster", 2.5, 1, 2.5)
	sign, _ := world.BlockState("oak_sign")
	spec, _ := signSpecOf(sign)
	for i, tc := range []struct {
		level        int
		creative     bool
		data         string
		opens, waxed bool
	}{
		{1, true, "{id:sign,is_waxed:1b}", true, false},
		{2, true, "{id:sign,is_waxed:1b}", false, true},
		{4, false, "{id:sign,is_waxed:1b}", true, false},
		{4, true, "{id:sign,is_waxed:0b}", true, false},
		{4, true, "{id:chest,is_waxed:1b}", true, false},
		{4, true, "{id:sign,x:5,y:5,z:5}", false, false},
	} {
		pos := world.Pos{X: 2 + i, Y: 1, Z: 0}
		s.SetOpLevel("Poster", tc.level)
		if tc.creative {
			sess.setMode(GameModeCreative)
		} else {
			sess.setMode(GameModeSurvival)
		}
		item, _, ok := parseItemPatch("block_entity_data="+tc.data, 0)
		if !ok {
			t.Fatal(tc.data)
		}
		s.setBlockAndBroadcast("Poster", pos, sign)
		s.placeSignEditor(sess, d, pos, spec, item.BlockEntityData)
		state, ok := s.signAt(d, pos)
		opens := s.signEditorHolder(d, pos) == sess
		if !ok || opens != tc.opens || state.waxed != tc.waxed {
			t.Errorf("%+v: open=%t state=%+v", tc, opens, state)
		}
	}
	if _, ok := s.signAt(d, world.Pos{X: 5, Y: 5, Z: 5}); ok {
		t.Error("item coordinates redirected sign placement")
	}
}

func TestSignEditorGeometry(t *testing.T) {
	pos := world.Pos{X: -14, Y: 6, Z: -32}
	for _, tc := range []struct {
		name, key, value string
		x, z             float64
		front            bool
	}{
		{"oak_sign", "rotation", "1", .5, .5, false},
		{"spruce_sign", "rotation", "0", .5, .5, true},
		{"spruce_sign", "rotation", "8", -1.5, .5, true},
		{"bamboo_hanging_sign", "rotation", "4", .5, 2.5, false},
		{"birch_wall_hanging_sign", "facing", "north", -1.5, .5, false},
		{"acacia_wall_sign", "facing", "south", 1.5, .0625, true},
		{"acacia_wall_sign", "facing", "south", 1.5, .0624, false},
		{"acacia_wall_sign", "facing", "west", .9376, .5, false},
		{"acacia_wall_sign", "facing", "west", .9374, .5, true},
		{"oak_wall_hanging_sign", "facing", "south", 1.5, .4999, false},
	} {
		b, ok := world.BlockState(tc.name)
		if !ok {
			t.Fatal(tc.name)
		}
		got, ok := signSideFor(float64(pos.X)+tc.x, float64(pos.Z)+tc.z, pos, with(b, tc.key, tc.value))
		if !ok || got != tc.front {
			t.Errorf("%+v: front=%t ok=%t", tc, got, ok)
		}
	}
}

func TestSignEditOwnership(t *testing.T) {
	s := simulationTestServer(t)
	d := s.dims[dimOverworld]
	pos := world.Pos{X: 2, Y: 0, Z: 0}
	a := placeSession(t, s, "Editor", 2.5, 0, 2.5)
	b := placeSession(t, s, "Other", 2.5, 0, 2.5)
	block, _ := world.BlockState("oak_sign")
	s.setBlockAndBroadcast("Editor", pos, block)
	write := func(actor *Session, line string) {
		var body protocol.Buffer
		body.Position(2, 0, 0)
		body.Bool(false)
		for _, text := range []string{line, "", "", ""} {
			body.String(text)
		}
		s.handleUpdateSign(actor, protocol.Packet{ID: IDPlayUpdateSignSB, Data: body.Bytes()})
	}
	s.claimSignEditor(d, pos, a)
	write(b, "intruder")
	if s.signEditorHolder(d, pos) != a {
		t.Fatal("another writer consumed the editor")
	}
	s.tickSignEditors()
	if s.signEditorHolder(d, pos) != a {
		t.Fatal("nearby editor expired")
	}
	a.setPos(2.5, 0, 25.5, 0, 0, true)
	write(a, "§kA§r§GB§oC")
	write(a, "replay")
	if text, _ := s.signAt(d, pos); text.Front[0] != "" || text.Back[0] != "A§GBC" || s.signEditorHolder(d, pos) != nil {
		t.Fatalf("text=%+v", text)
	}
	s.claimSignEditor(d, pos, a)
	s.tickSignEditors()
	a.setPos(2.5, 0, 2.5, 0, 0, true)
	write(a, "expired")
	if text, _ := s.signAt(d, pos); text.Back[0] != "A§GBC" || s.signEditorHolder(d, pos) != nil {
		t.Fatalf("expired edit: %+v", text)
	}
}
