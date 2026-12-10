//go:build blackbox

package blackbox

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mc-go/internal/server"
)

func TestJavaWhitelistReloadDocumentParity(t *testing.T) {
	const operator, member = "WhiteReloadOp", "WhiteReloadUser"
	const refused = "multiplayer.disconnect.not_whitelisted"
	uuid := server.DashUUID(offlineUUIDBlackbox(member))
	seed := fmt.Sprintf(`[{"uuid":"%s","name":"%s"}]`, uuid, member)
	rows := []struct {
		name, document, refusal string
		listed                  []string
	}{
		{"missing-file", "", "", []string{member}},
		{"malformed-json", `[{"uuid":`, refused, nil},
		{"null-document", `null`, refused, nil},
		{"whitespace-document", " ", refused, nil},
		{"missing-profile", `[{}]`, refused, nil},
		{"invalid-uuid", `[{"uuid":"not-a-uuid","name":"WhiteReloadUser"}]`, refused, nil},
		{"compact-uuid", fmt.Sprintf(`[{"uuid":"%s","name":"WhiteReloadUser"}]`, strings.ReplaceAll(uuid, "-", "")), refused, nil},
		{"short-uuid-groups", `[{"uuid":"1-2-3-4-5","name":"ShortAlias"}]`, refused, []string{"ShortAlias"}},
		{"missing-name", fmt.Sprintf(`[{"uuid":"%s"}]`, uuid), refused, nil},
		{"empty-name", fmt.Sprintf(`[{"uuid":"%s","name":""}]`, uuid), "", []string{""}},
		{"numeric-name", fmt.Sprintf(`[{"uuid":"%s","name":123}]`, uuid), "", []string{"123"}},
		{"field-case", fmt.Sprintf(`[{"UUID":"%s","Name":"WhiteReloadUser"}]`, uuid), refused, nil},
		{"mixed-valid-and-invalid", fmt.Sprintf(`[{"uuid":"not-a-uuid","name":"InvalidUUID"},{},{"uuid":"%s","name":"WhiteReloadUser"}]`, uuid), "", []string{member}},
		{"null-before-valid", fmt.Sprintf(`[null,{"uuid":"%s","name":"WhiteReloadUser"}]`, uuid), refused, nil},
		{"number-between-valid", fmt.Sprintf(`[{"uuid":"%s","name":"FirstAlias"},123,{"uuid":"%s","name":"NextAlias"}]`, uuid, uuid), "", []string{"FirstAlias"}},
		{"duplicate-uuid", fmt.Sprintf(`[{"uuid":"%s","name":"PreviousAlias"},{"uuid":"%s","name":"LatestAlias"}]`, uuid, strings.ToUpper(uuid)), "", []string{"LatestAlias"}},
	}
	files := map[string]string{"ops.json": opsJSONFor(operator), "whitelist.json": seed}
	runJavaWhitelistFixture(t, files, func(t *testing.T, addr, dir string) {
		op := activeWhitelistPlayer(t, addr, operator)
		defer op.conn.Close()
		checkAdminCommandReply(t, op, "whitelist on", "commands.whitelist.enabled")
		path := filepath.Join(dir, "whitelist.json")
		replace := func(t *testing.T, body string) {
			t.Helper()
			if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		for _, row := range rows {
			t.Run(row.name, func(t *testing.T) {
				replace(t, seed)
				checkAdminCommandReply(t, op, "whitelist reload", "commands.whitelist.reloaded")
				checkWhitelistListReply(t, op, []string{member})

				if row.document == "" {
					if err := os.Remove(path); err != nil {
						t.Fatal(err)
					}
				} else {
					replace(t, row.document)
				}
				checkAdminCommandReply(t, op, "whitelist reload", "commands.whitelist.reloaded")
				checkWhitelistListReply(t, op, row.listed)
				after, err := os.ReadFile(path)
				if row.document == "" {
					if !os.IsNotExist(err) {
						t.Fatalf("reload changed the missing file: bytes %q, error %v", after, err)
					}
				} else if err != nil || !bytes.Equal(after, []byte(row.document)) {
					t.Fatalf("reload changed saved bytes: got %q, want %q, error %v", after, row.document, err)
				}
				peer := checkWhitelistIdentityLogin(t, addr, member, row.name, row.refusal)
				if row.refusal == "" {
					visibilityPing(t, peer, 9880, nil)
					_ = peer.conn.Close()
					checkReentryStatus(t, addr, "after the member leaves", offlineStatusSample(operator))
				}
			})
		}
	})
}
