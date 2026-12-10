//go:build blackbox

package blackbox

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestJavaOperatorStartupDocumentParity(t *testing.T) {
	const player = "OpLoadControl"
	jar := blackboxJar(t)
	valid := opsJSONFor(player)
	rows := []struct {
		name, document string
		operator       bool
	}{
		{"missing", "", false},
		{"null", "null", false},
		{"truncated", valid[:len(valid)-1] + `,{"uuid":`, false},
		{"wrong-root", `{"unexpected":"object"}`, false},
		{"valid", valid, true},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			for _, endpoint := range []string{"vanilla", "mc-go"} {
				t.Run(endpoint, func(t *testing.T) {
					port, ok := freePort()
					if !ok {
						t.Skip("loopback binds unavailable")
					}
					dir := t.TempDir()
					files := make(map[string]string)
					if row.document != "" {
						files["ops.json"] = row.document
					}
					settings := map[string]string{
						"server-ip": "127.0.0.1", "view-distance": "2", "simulation-distance": "2",
						"network-compression-threshold": "-1",
					}
					var addr string
					var say func(string)
					var wait func() int
					if endpoint == "vanilla" {
						addr, say, wait = vanillaConsole(t, jar, port, settings, files, dir)
					} else {
						writeVanillaServerDir(t, dir, port, settings, files)
						host := startDedicatedConsole(t, dir, port)
						addr, wait = host.addr, host.wait
						say = func(line string) {
							if _, err := io.WriteString(host.input, line+"\n"); err != nil {
								t.Fatal(err)
							}
						}
					}
					checkEmptyFile := func(phase string) {
						t.Helper()
						data, err := os.ReadFile(filepath.Join(dir, "ops.json"))
						if err != nil || string(data) != "[]" {
							t.Fatalf("%s ops.json = %q, want [] (read error %v)", phase, data, err)
						}
					}

					if !row.operator {
						checkEmptyFile("startup")
					}
					peer := activeWhitelistPlayer(t, addr, player)
					defer peer.conn.Close()
					if row.operator {
						checkWhitelistListReply(t, peer, nil)
					} else {
						checkOperatorStartupPermission(t, peer)
					}
					_ = peer.conn.Close()
					say("stop")
					if code := wait(); code != 0 {
						t.Fatalf("dedicated stop exit = %d", code)
					}
					if !row.operator {
						checkEmptyFile("after stop")
					}
				})
			}
		})
	}
}

func checkOperatorStartupPermission(t *testing.T, peer playSession) {
	t.Helper()
	want := map[string]any{
		"color": "red",
		"extra": nbt.List{Elem: nbt.TagCompound, Items: []any{
			map[string]any{"translate": "command.unknown.command"},
		}},
		"text": "",
	}
	sendCommand(t, peer.pw, "whitelist list")
	appearanceReadUntil(t, peer, func(p protocol.Packet) bool {
		if p.ID != server.IDPlaySystemChatCB {
			return false
		}
		r := bytes.NewReader(p.Data)
		value, err := nbt.ReadUnnamed(r)
		overlay, overlayErr := r.ReadByte()
		if err != nil || overlayErr != nil || overlay != 0 || r.Len() != 0 || !reflect.DeepEqual(value, want) {
			t.Fatalf("nonoperator whitelist reply = %#v (decode errors %v, %v), want %#v", value, err, overlayErr, want)
		}
		return true
	})
	visibilityPing(t, peer, 9811, nil)
}
