package blackbox

import (
	"bytes"
	"context"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestJavaUTF8CommandWireParity(t *testing.T) {
	const name = "UTF8Wire"
	targets := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor(name)}, func(s *server.Server) {
		s.SetOpLevel(name, 4)
	})
	defer targets.cleanup()
	disguised := server.LatestVersion().IDs.PlayDisguisedChat
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			peer := openChatTestPeer(t, target.addr, name)
			send := func(middle string) {
				var body protocol.Buffer
				text := "say a" + middle + "z"
				body.VarInt(int32(len(text)))
				body.Raw([]byte(text))
				sendChatWirePacket(t, peer, server.IDPlayChatCommandSB, body.Bytes())
			}
			for _, sample := range []struct{ wire, text string }{
				{"\xe2\x82", "�"},
				{"\xff\xfe", "��"},
				{"\xed\xa0\x80", "�"},
				{"\xed\xa0", "�"},
				{"\xe0\x80\x80", "���"},
				{"\xf0\x90\x80", "�"},
				{"\xf4\x90\x80\x80", "����"},
				{"\xc0\x8a", "��"},
				{"\x80\x80", "��"},
				{"\xe2\x82\xe2\x82", "��"},
				{"😀", "😀"},
			} {
				send(sample.wire)
				ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
				p, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool {
					return p.ID == disguised || p.ID == server.IDPlayDisconnect
				})
				cancel()
				if err != nil || p.ID != disguised {
					t.Fatalf("input %x returned packet %#x: %v", sample.wire, p.ID, err)
				}
				got, err := nbt.ReadUnnamed(bytes.NewReader(p.Data))
				if want := "a" + sample.text + "z"; err != nil || got != want {
					t.Fatalf("input %x decoded to %#v, want %q: %v", sample.wire, got, want, err)
				}
			}
			send("\x00")
			ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
			defer cancel()
			p, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool {
				return p.ID == server.IDPlayDisconnect
			})
			if err != nil || chatKey(p.Data) != "multiplayer.disconnect.illegal_characters" {
				t.Fatalf("NUL disconnect %x: %v", p.Data, err)
			}
		})
	}
}
