//go:build blackbox

package blackbox

import (
	"bytes"
	"reflect"
	"testing"
	"time"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// TestBlockUseLoadingWireParity holds Player Loaded after the initial
// teleport. A valid prediction can be ignored while the codec is still live.
func TestBlockUseLoadingWireParity(t *testing.T) {
	const prefix = "Internal Exception: io.netty.handler.codec.DecoderException: "
	const failed = prefix + "Failed to decode packet 'serverbound/minecraft:use_item_on'"
	const extra = prefix + "java.io.IOException: Packet play/serverbound/minecraft:use_item_on (ServerboundUseItemOnPacket) was larger than I expected, found 2 bytes extra whilst reading packet serverbound/minecraft:use_item_on"
	body := func(face, seq int32) []byte {
		var b protocol.Buffer
		b.VarInt(0)
		b.Position(0, -61, 0)
		b.VarInt(face)
		b.Float(0.5)
		b.Float(1)
		b.Float(0.5)
		b.Bool(false)
		b.Bool(false)
		b.VarInt(seq)
		return b.Bytes()
	}
	valid := body(1, 700)
	cases := []struct {
		name   string
		data   []byte
		detail string
	}{
		{"LoadValid", valid, ""},
		{"LoadPos", valid[:8], failed},
		{"LoadFace", body(6, 700), failed},
		{"LoadCursor", valid[:21], failed},
		{"LoadSeq", valid[:len(valid)-1], failed},
		{"LoadExtra", append(bytes.Clone(valid), 1, 2), extra},
	}
	var names []string
	for _, tc := range cases {
		names = append(names, tc.name)
	}
	targets := requireBlackboxFiles(t, map[string]string{"view-distance": "2", "simulation-distance": "2"}, map[string]string{"ops.json": opsJSONFor(names...)}, nil)
	defer targets.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			for _, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					c, r, w := joinPlayQuietView(t, target.addr, tc.name, 2)
					defer c.Close()
					waitTeleportBlackbox(t, c, r, w, 1)
					if err := c.SetDeadline(time.Now().Add(10 * time.Second)); err != nil {
						t.Fatal(err)
					}
					cl := playSession{conn: c, pr: r, pw: w}
					appearanceFence(t, cl, "use-admitted", nil)
					noAck := func(p protocol.Packet) {
						if p.ID == server.IDPlayBlockChangedAck {
							t.Fatalf("unexpected prediction ack %x", p.Data)
						}
					}
					appearanceWrite(t, cl, server.IDPlayUseItemOnSB, tc.data)
					if tc.detail == "" {
						appearanceFence(t, cl, "use-held", noAck)
						appearanceWrite(t, cl, server.IDPlayPlayerLoadedSB, nil)
						// A lower sequence exposes an early acknowledgment even
						// if both predictions were processed in the same tick.
						appearanceWrite(t, cl, server.IDPlayUseItemOnSB, body(1, 201))
						appearanceReadUntil(t, cl, func(p protocol.Packet) bool {
							if p.ID != server.IDPlayBlockChangedAck {
								return false
							}
							if !bytes.Equal(p.Data, protocol.AppendVarInt(nil, 201)) {
								t.Fatalf("expected only seq 201, got %x", p.Data)
							}
							return true
						})
						appearanceFence(t, cl, "use-ready", noAck)
						return
					}
					if err := c.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
						t.Fatal(err)
					}
					disconnected := false
					for {
						p, err := r.ReadPacket()
						if err != nil {
							if !disconnected || !loginBodyPeerClosed(err) {
								t.Fatalf("typed disconnect=%v, read=%v", disconnected, err)
							}
							return
						}
						noAck(p)
						if p.ID != server.IDPlayDisconnect {
							if !disconnected {
								answerLiveness(t, cl, p)
							}
							continue
						}
						buf := bytes.NewReader(p.Data)
						root, err := nbt.ReadUnnamed(buf)
						want := map[string]any{"translate": "disconnect.genericReason", "with": nbt.List{Elem: nbt.TagString, Items: []any{tc.detail}}}
						if disconnected || err != nil || buf.Len() != 0 || !reflect.DeepEqual(root, want) {
							t.Errorf("disconnect=%#v error=%v trailing=%d, want %#v", root, err, buf.Len(), want)
						}
						disconnected = true
					}
				})
			}
		})
	}
}
