package blackbox

import (
	"bytes"
	"reflect"
	"testing"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestTitlePacketShapesWireParity(t *testing.T) {
	const name = "TitleWire"
	targets := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor(name)}, func(s *server.Server) {
		s.SetOpLevel(name, 4)
	})
	defer targets.cleanup()
	ids := server.LatestVersion().IDs
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			peer := openChatTestPeer(t, target.addr, name)
			assertBody := func(cmd string, id int32, check func([]byte)) {
				t.Helper()
				seen := 0
				for _, p := range capturePlayCommand(t, peer, cmd, id) {
					if p.ID == id {
						seen++
						check(p.Data)
					}
				}
				if seen != 1 {
					t.Fatalf("%q emitted %d packets %#x, want one", cmd, seen, id)
				}
			}
			for _, tc := range []struct {
				cmd  string
				body []byte
			}{{"title @s clear", []byte{0}}, {"title @s reset", []byte{1}}} {
				assertBody(tc.cmd, ids.PlayClearTitles, func(body []byte) {
					if !bytes.Equal(body, tc.body) {
						t.Fatalf("%s body %x, want %x", tc.cmd, body, tc.body)
					}
				})
			}
			var animation protocol.Buffer
			animation.Int(0)
			animation.Int(65537)
			animation.Int(257)
			assertBody("title @s times 0t 65537t 257t", ids.PlaySetTitlesAnimation, func(body []byte) {
				if !bytes.Equal(body, animation.Bytes()) {
					t.Fatalf("Set Titles Animation body %x, want %x", body, animation.Bytes())
				}
			})
			for _, tc := range []struct {
				action string
				id     int32
			}{{"title", ids.PlaySetTitleText}, {"subtitle", ids.PlaySetSubtitleText}, {"actionbar", ids.PlayActionBarText}} {
				plain := []byte("\x08\x00\x0aDocs\xed\xa0\xbc\xed\xbc\x8e")
				assertBody(`title @s `+tc.action+` "Docs🌎"`, tc.id, func(body []byte) {
					if !bytes.Equal(body, plain) {
						t.Fatalf("%s literal body %x, want %x", tc.action, body, plain)
					}
				})
				assertBody(`title @s `+tc.action+` {text:"status",color:"red",bold:true}`, tc.id, func(body []byte) {
					reader := bytes.NewReader(body)
					value, err := nbt.ReadUnnamed(reader)
					want := map[string]any{"text": "status", "color": "red", "bold": int8(1)}
					if err != nil || reader.Len() != 0 || !reflect.DeepEqual(value, want) {
						t.Fatalf("%s styled component %#v, want %#v: %v", tc.action, value, want, err)
					}
				})
			}
		})
	}
}
