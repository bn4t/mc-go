package server

import (
	"errors"
	"strings"
	"testing"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/world"
)

func testBlockPacket(mode int32, message string) []byte {
	var b protocol.Buffer
	b.Position(4, 0, 4)
	b.VarInt(mode)
	b.String(message)
	return b.Bytes()
}
func TestTestBlockDecodeAndNativeDefaults(t *testing.T) {
	data := testBlockPacket(-1, "  λ raw:[]  ")
	edit, err := readTestBlockEdit(protocol.NewPacketReader(data), ProtocolVersion)
	if err != nil || edit.mode != "start" || edit.message != "  λ raw:[]  " || edit.pos != (world.Pos{X: 4, Y: 0, Z: 4}) {
		t.Fatal("packet", edit, err)
	}
	for n := 0; n < len(data); n++ {
		if _, err := readTestBlockEdit(protocol.NewPacketReader(data[:n]), ProtocolVersion); err == nil {
			t.Fatal("truncated packet accepted", n)
		}
	}
	fields := testBlockSavedFields(map[string]any{"mode": "START", "message": int32(42), "powered": "bad", "unknown": int32(1)})
	if fields["mode"] != "fail" || fields["message"] != "" || fields["powered"] != int8(0) || len(fields) != 3 {
		t.Fatal("native defaults", fields)
	}
}
func TestTestBlockEditorStateAndPermission(t *testing.T) {
	s := New("unused")
	d := s.dims[dimOverworld]
	pos := world.Pos{X: 4, Y: 0, Z: 4}
	state := mkBlockState(t, "test_block", map[string]string{"mode": "log"})
	d.w.SetBlock(pos, state)
	g := s.testBlockAt(d, pos)
	if g == nil || g.fields["mode"] != "log" {
		t.Fatal("constructor mode", g)
	}
	g.fields["powered"] = int8(1)
	sess := placeSession(t, s, "TestEditor", .5, .5, .5)
	sess.setMode(GameModeCreative)
	s.handleSetTestBlock(sess, protocol.Packet{Data: testBlockPacket(3, " edited λ ")})
	mode, _ := world.StateProperty(d.w.GetBlock(pos), "mode")
	if mode != "accept" || g.fields["mode"] != "accept" || g.fields["message"] != " edited λ " || g.fields["powered"] != int8(1) {
		t.Fatal("editor mutation", mode, g.fields)
	}
	sess.setMode(GameModeSurvival)
	s.handleSetTestBlock(sess, protocol.Packet{Data: testBlockPacket(0, "denied")})
	if g.fields["mode"] != "accept" {
		t.Fatal("survival edit accepted")
	}
	sess.setMode(GameModeCreative)
	s.OpsRequired = true
	s.handleSetTestBlock(sess, protocol.Packet{Data: testBlockPacket(0, "denied")})
	if g.fields["mode"] != "accept" {
		t.Fatal("non-op edit accepted")
	}
	s.OpsRequired = false
	d.w.SetBlock(pos, world.Air)
	delete(d.genericBE, pos)
	s.handleSetTestBlock(sess, protocol.Packet{Data: testBlockPacket(0, "wrong target")})
	if d.genericBE[pos] != nil {
		t.Fatal("missing target created BE")
	}
}
func TestTestBlockNativePersistence(t *testing.T) {
	s := nativeSaveTestServer(t)
	pos := world.Pos{X: 4, Y: 0, Z: 4}
	s.runSetblock("P", []string{"4", "0", "4", `test_block[mode=log]{mode:"accept",message:"saved λ",powered:1b,unknown:1}`})
	if err := s.SaveWorld(); err != nil {
		t.Fatal(err)
	}
	restored := nativeSaveTestServer(t)
	restored.WorldDir = s.WorldDir
	if err := restored.LoadWorld(); err != nil {
		t.Fatal(err)
	}
	d := restored.dims[dimOverworld]
	mode, _ := world.StateProperty(d.w.GetBlock(pos), "mode")
	fields, ok := restored.blockEntitySaveMap(d, pos)
	if !ok || mode != "log" || fields["mode"] != "accept" || fields["message"] != "saved λ" || fields["powered"] != int8(1) {
		t.Fatal("native restore", mode, fields, ok)
	}
	if _, ok := fields["unknown"]; ok {
		t.Fatal("unknown native field retained")
	}
	g := restored.testBlockAt(d, pos)
	g.fields["message"] = "saved again"
	if err := restored.SaveWorld(); err != nil {
		t.Fatal(err)
	}
	again := nativeSaveTestServer(t)
	again.WorldDir = s.WorldDir
	if err := again.LoadWorld(); err != nil {
		t.Fatal(err)
	}
	fields, ok = again.blockEntitySaveMap(again.dims[dimOverworld], pos)
	if !ok || fields["message"] != "saved again" {
		t.Fatal("field-only persistence", fields, ok)
	}
}

func TestTestBlockMessageBoundaries(t *testing.T) {
	for _, x := range []struct {
		text  string
		valid bool
	}{
		{strings.Repeat("a", 32767), true},
		{strings.Repeat("💠", 16383) + "a", true},
		{strings.Repeat("漢", 32767), true},
		{strings.Repeat("💠", 16384), false},
		{strings.Repeat("a", 32768), false},
		{strings.Repeat("漢", 32767) + "a", false},
	} {
		var b protocol.Buffer
		b.Position(-33554432, -2048, 33554431)
		b.VarInt(-2147483648)
		writeJavaString(&b, x.text)
		r := protocol.NewPacketReader(b.Bytes())
		got, err := readTestBlockEdit(r, ProtocolVersion)
		if (err == nil) != x.valid || x.valid && (r.Remaining() != 0 || got.mode != "start" || got.message != x.text || got.pos != (world.Pos{X: -33554432, Y: -2048, Z: 33554431})) {
			t.Fatalf("message of %d bytes, valid=%t, err=%v", len(x.text), x.valid, err)
		}
	}
}

func TestTestBlockOversizeSave(t *testing.T) {
	s := nativeSaveTestServer(t)
	d := s.dims[dimOverworld]
	pos := world.Pos{X: 4, Y: 0, Z: 4}
	if tag, err := s.blockQueryTag(d, pos); err != nil || tag != nil {
		t.Fatalf("missing block %x, %v", tag, err)
	}
	s.runSetblock("P", []string{"4", "0", "4", `test_block[mode=accept]{mode:"accept",message:"seed",powered:1b}`})
	g := s.testBlockAt(d, pos)
	limit := strings.Repeat("漢", 21845)
	g.fields["message"] = limit
	if _, payload, ok := s.blockEntityUpdateAt(d, pos); !ok || len(payload) <= 65535 {
		t.Fatal("valid update lost")
	}
	if tag, err := s.blockQueryTag(d, pos); err != nil || len(tag) <= 65535 {
		t.Fatal("valid query lost", err)
	}
	g.fields["message"] = limit + "A"
	if _, payload, ok := s.blockEntityUpdateAt(d, pos); !ok || payload != nil {
		t.Fatal("expected an unencodable update")
	}
	if tag, err := s.blockQueryTag(d, pos); !errors.Is(err, nbt.ErrBadString) || tag != nil {
		t.Fatal("query should be skipped", err)
	}
	if err := s.SaveWorld(); err != nil {
		t.Fatal(err)
	}
	if g.fields["message"] != limit+"A" {
		t.Fatal("saving altered live message")
	}
	restored := nativeSaveTestServer(t)
	restored.WorldDir = s.WorldDir
	if err := restored.LoadWorld(); err != nil {
		t.Fatal(err)
	}
	fields, ok := restored.blockEntitySaveMap(restored.dims[dimOverworld], pos)
	if !ok || fields["mode"] != "accept" || fields["message"] != "" || fields["powered"] != int8(1) {
		t.Fatal("bad saved fallback")
	}
}
