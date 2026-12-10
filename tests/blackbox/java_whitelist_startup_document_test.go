//go:build blackbox

package blackbox

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"

	"mc-go/internal/server"
)

func TestJavaWhitelistStartupDocumentParity(t *testing.T) {
	const operator, member = "WhiteStartOp", "WhiteStartUser"
	const refused = "multiplayer.disconnect.not_whitelisted"
	uuid := server.DashUUID(offlineUUIDBlackbox(member))
	jar := blackboxJar(t)
	rows := []struct {
		name, document, disk, refusal string
		listed                        []string
	}{
		{"missing", "", "[]", refused, nil},
		{"null", "null", "null", refused, nil},
		{"malformed", `[{"uuid":`, `[{"uuid":`, refused, nil},
		{
			name: "mixed-duplicate",
			document: fmt.Sprintf(`[{"uuid":"%s","name":"PriorAlias"},{},{"uuid":"%s","name":"LatestAlias"}]`,
				uuid, uuid),
			listed: []string{"LatestAlias"},
		},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			for _, endpoint := range []string{"vanilla", "mc-go"} {
				t.Run(endpoint, func(t *testing.T) {
					port, ok := freePort()
					if !ok {
						t.Skip("loopback binds blocked in this environment")
					}
					dir := t.TempDir()
					files := map[string]string{"ops.json": opsJSONFor(operator)}
					if row.document != "" {
						files["whitelist.json"] = row.document
					}
					settings := map[string]string{
						"server-ip": "127.0.0.1", "white-list": "true", "view-distance": "2", "simulation-distance": "2",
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
					want := row.disk
					if want == "" {
						want = row.document
					}
					checkFile := func(phase string) {
						t.Helper()
						data, err := os.ReadFile(filepath.Join(dir, "whitelist.json"))
						if err != nil || string(data) != want {
							t.Fatalf("%s whitelist.json = %q, want %q (read error %v)", phase, data, want, err)
						}
					}
					checkFile("startup")
					op := activeWhitelistPlayer(t, addr, operator)
					defer op.conn.Close()
					checkWhitelistListReply(t, op, row.listed)
					peer := checkWhitelistIdentityLogin(t, addr, member, row.name, row.refusal)
					if row.refusal == "" {
						visibilityPing(t, peer, 9871, nil)
					}
					_ = peer.conn.Close()
					_ = op.conn.Close()
					say("stop")
					if code := wait(); code != 0 {
						t.Fatalf("dedicated server stop exit = %d", code)
					}
					checkFile("after stop")
				})
			}
		})
	}
}
