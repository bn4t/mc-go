package nbt

import (
	"bytes"
	"errors"
	"reflect"
	"testing"
)

func roundTrip(t *testing.T, name string, v any) any {
	t.Helper()
	var buf bytes.Buffer
	if err := WriteNamed(&buf, name, v); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
	gotName, got, err := ReadNamed(&buf)
	if err != nil {
		t.Fatalf("read %s: %v", name, err)
	}
	if gotName != name {
		t.Fatalf("name = %q, want %q", gotName, name)
	}
	return got
}

func TestAllScalarTags(t *testing.T) {
	cases := []any{
		int8(-5), int16(-300), int32(-70000), int64(-1 << 40),
		float32(1.5), float64(-3.25),
		[]byte{0, 1, 2, 255}, "hello",
		[]int32{1, -2, 3}, []int64{-1, 2},
	}
	for _, v := range cases {
		if got := roundTrip(t, "v", v); !reflect.DeepEqual(got, v) {
			t.Fatalf("round trip %#v gave %#v", v, got)
		}
	}
}

func TestNestedCompoundAndList(t *testing.T) {
	v := map[string]any{
		"name":   "steve",
		"health": float32(20),
		"pos":    List{Elem: TagDouble, Items: []any{1.5, 65.0, -3.25}},
		"inner": map[string]any{
			"flag": int8(1),
			"ids":  List{Elem: TagInt, Items: []any{int32(1), int32(2)}},
		},
		"empty": List{Elem: TagEnd, Items: []any{}},
	}
	got, ok := roundTrip(t, "root", v).(map[string]any)
	if !ok {
		t.Fatalf("root type %T", got)
	}
	if got["name"] != "steve" || got["health"] != float32(20) {
		t.Fatalf("scalars = %+v", got)
	}
	pos, ok := got["pos"].(List)
	if !ok || pos.Elem != TagDouble || len(pos.Items) != 3 {
		t.Fatalf("pos = %+v", got["pos"])
	}
	inner, ok := got["inner"].(map[string]any)
	if !ok || inner["flag"] != int8(1) {
		t.Fatalf("inner = %+v", got["inner"])
	}
}

func TestUnnamedCompoundSequence(t *testing.T) {
	// text and bold share a bucket. A packet can supply their order
	// without changing the ordinary fallback or the decoded values.
	value := map[string]any{"extra": List{Elem: TagCompound, Items: []any{map[string]any{"text": "Part", "bold": int8(1)}}}}
	var ordered, plain bytes.Buffer
	if err := WriteUnnamedSeq(&ordered, value, []string{"text", "bold"}); err != nil {
		t.Fatal(err)
	}
	if err := WriteUnnamed(&plain, value); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		buf           *bytes.Buffer
		first, second string
	}{
		{&ordered, "text", "bold"}, {&plain, "bold", "text"},
	} {
		data := tc.buf.Bytes()
		first, second := bytes.Index(data, []byte(tc.first)), bytes.Index(data, []byte(tc.second))
		if first < 0 || second <= first {
			t.Fatalf("expected %s before %s in %x", tc.first, tc.second, data)
		}
		got, err := ReadUnnamed(tc.buf)
		if err != nil || !reflect.DeepEqual(got, value) || tc.buf.Len() != 0 {
			t.Fatalf("round trip %#v, %v", got, err)
		}
	}
}

func TestKnownEncoding(t *testing.T) {
	// TAG_Byte named "b" with value 5 must encode as 01 00 01 'b' 05.
	var buf bytes.Buffer
	if err := WriteNamed(&buf, "b", int8(5)); err != nil {
		t.Fatal(err)
	}
	want := []byte{1, 0, 1, 'b', 5}
	if !bytes.Equal(buf.Bytes(), want) {
		t.Fatalf("encoding = %x, want %x", buf.Bytes(), want)
	}
}

func TestTruncatedFails(t *testing.T) {
	for _, raw := range [][]byte{{}, {10}, {10, 0}, {1, 0, 1, 'b'}} {
		if _, _, err := ReadNamed(bytes.NewReader(raw)); err == nil {
			t.Fatalf("expected error for %x", raw)
		}
	}
}

func TestBadTagFails(t *testing.T) {
	var buf bytes.Buffer
	if err := WriteNamed(&buf, "ok", int32(1)); err != nil {
		t.Fatal(err)
	}
	raw := buf.Bytes()
	raw[0] = 99 // corrupt root tag
	if _, _, err := ReadNamed(bytes.NewReader(raw)); err == nil {
		t.Fatal("expected error for unknown tag")
	}
}

func TestUnknownGoTypeFails(t *testing.T) {
	var buf bytes.Buffer
	if err := WriteNamed(&buf, "x", uint16(1)); err == nil {
		t.Fatal("expected error for unsupported Go type")
	}
}

func TestWriteRejectsInvalidListElements(t *testing.T) {
	cases := []struct {
		name  string
		value any
		want  error
	}{
		{"mixed", List{Elem: TagFloat, Items: []any{float32(1), "x"}}, ErrBadList},
		{"wrong declared type", List{Elem: TagInt, Items: []any{"x"}}, ErrBadList},
		{"nonempty end", List{Elem: TagEnd, Items: []any{int32(1)}}, ErrBadList},
		{"unknown element", List{Elem: TagInt, Items: []any{uint16(1)}}, ErrUnknownTag},
		{"unknown list type", List{Elem: 99}, ErrUnknownTag},
		{"nested", map[string]any{"items": List{Elem: TagList, Items: []any{List{Elem: TagByte, Items: []any{int8(1), "x"}}}}}, ErrBadList},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := WriteUnnamed(&bytes.Buffer{}, tc.value); !errors.Is(err, tc.want) {
				t.Fatalf("WriteUnnamed() error = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestIndependentCompoundSequences(t *testing.T) {
	first := map[string]any{"a": int32(1), "q": int32(2)}
	second := map[string]any{"a": int32(1), "q": int32(2)}
	original := List{Elem: TagCompound, Items: []any{first, second}}
	var raw bytes.Buffer
	if err := WriteUnnamedWithOrder(&raw, original, func(m map[string]any) []string {
		if reflect.ValueOf(m) == reflect.ValueOf(first) {
			return []string{"q", "a"}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	var keys [][]string
	decoded, err := ReadUnnamedWithOrder(bytes.NewReader(raw.Bytes()), func(m map[string]any, seq []string) {
		keys = append(keys, seq)
	})
	if err != nil || !reflect.DeepEqual(original, decoded) || !reflect.DeepEqual(keys, [][]string{{"q", "a"}, {"a", "q"}}) {
		t.Fatalf("got %v %v %v", decoded, keys, err)
	}
	// A duplicate overwrites the value without moving the key.
	data := []byte{TagCompound, TagByte, 0, 1, 'q', 1, TagByte, 0, 1, 'a', 2, TagByte, 0, 1, 'q', 3, TagEnd}
	keys = nil
	value, err := ReadUnnamedWithOrder(bytes.NewReader(data), func(_ map[string]any, seq []string) { keys = append(keys, seq) })
	if err != nil || !reflect.DeepEqual(value, map[string]any{"q": int8(3), "a": int8(2)}) || !reflect.DeepEqual(keys, [][]string{{"q", "a"}}) {
		t.Fatalf("duplicate %v %v %v", value, keys, err)
	}
}
