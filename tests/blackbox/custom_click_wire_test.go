package blackbox

import (
	"bytes"
	"strings"
	"testing"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestCustomClickActionParity(t *testing.T) {
	packet := func(id string, tagged []byte) []byte {
		var body protocol.Buffer
		body.String(id)
		body.VarInt(int32(len(tagged)))
		body.Raw(tagged)
		return body.Bytes()
	}
	click := func(tagged []byte) []byte { return packet("example:click", tagged) }
	encodeTag := func(value any) []byte {
		var body bytes.Buffer
		if err := nbt.WriteUnnamed(&body, value); err != nil {
			t.Fatal(err)
		}
		return body.Bytes()
	}
	compound := func(depth int) []byte {
		body := []byte{nbt.TagCompound}
		for range depth - 1 {
			body = append(body, nbt.TagCompound, 0, 1, 'x')
		}
		return append(body, make([]byte, depth)...)
	}
	stringAtLimit := strings.Repeat("🙂", 8183)
	cases := []struct {
		name   string
		body   []byte
		accept bool
	}{
		{"missing packet", nil, false},
		{"invalid identifier", packet("example:Click", []byte{0}), false},
		{"missing optional tag", click(nil), false},
		{"absent tag", click([]byte{0}), true},
		{"empty compound", click([]byte{nbt.TagCompound, 0}), true},
		{"unknown type of empty list", click([]byte{nbt.TagList, 99, 0, 0, 0, 0}), true},
		{"negative list length", click([]byte{nbt.TagList, nbt.TagByte, 255, 255, 255, 255}), false},
		{"unknown root tag", click([]byte{99}), false},
		{"padding inside the slice", click([]byte{0, 99}), true},
		{"trailing data outside the slice", append(click([]byte{0}), 0), false},
		{"outer size at limit", click(make([]byte, 65536)), true},
		{"outer size past limit", click(make([]byte, 65537)), false},
		{"byte array budget at limit", click(encodeTag(make([]byte, 32744))), true},
		{"byte array budget past limit", click(encodeTag(make([]byte, 32745))), false},
		{"supplementary string budget at limit", click(encodeTag(stringAtLimit)), true},
		{"supplementary string budget past limit", click(encodeTag(stringAtLimit + "x")), false},
		{"depth at limit", click(compound(16)), true},
		{"depth past limit", click(compound(17)), false},
	}
	packets := make([]commonPacketCase, 0, len(cases))
	for _, tc := range cases {
		packets = append(packets, commonPacketCase{
			name: tc.name, configID: server.IDConfigCustomClickAction, playID: server.IDPlayCustomClickActionSB,
			data: tc.body, accept: tc.accept,
		})
	}
	testCommonPackets(t, packets)
}
