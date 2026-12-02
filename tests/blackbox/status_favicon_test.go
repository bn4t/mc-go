package blackbox

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"mc-go/internal/server"
)

func statusIconFixture(t *testing.T, height int, pixel color.NRGBA) string {
	t.Helper()
	icon := image.NewNRGBA(image.Rect(0, 0, 64, height))
	icon.SetNRGBA(13, 17, pixel)
	var buf bytes.Buffer
	if err := png.Encode(&buf, icon); err != nil {
		t.Fatal(err)
	}
	return buf.String()
}

func TestServerStatusFaviconParity(t *testing.T) {
	serverIcon := statusIconFixture(t, 64, color.NRGBA{R: 211, G: 22, B: 71, A: 149})
	worldIcon := statusIconFixture(t, 64, color.NRGBA{R: 3, G: 191, B: 83, A: 255})
	shortIcon := statusIconFixture(t, 32, color.NRGBA{R: 19, A: 255})
	for _, fixture := range []struct {
		name  string
		files map[string]string
		want  string
	}{
		{"missing", nil, ""},
		{"server icon", map[string]string{"server-icon.png": serverIcon}, serverIcon},
		{"world icon", map[string]string{"world/icon.png": worldIcon}, worldIcon},
		{"server precedence", map[string]string{"server-icon.png": serverIcon, "world/icon.png": worldIcon}, serverIcon},
		{"wrong size server icon", map[string]string{"server-icon.png": shortIcon, "world/icon.png": worldIcon}, ""},
		{"corrupt server icon", map[string]string{"server-icon.png": "incomplete PNG"}, ""},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			peers := requireBlackboxFiles(t, nil, fixture.files, func(s *server.Server) {
				s.ServerDir = t.TempDir()
				s.WorldDir = filepath.Join(s.ServerDir, "world")
				for name, body := range fixture.files {
					path := filepath.Join(s.ServerDir, name)
					if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
						t.Fatal(err)
					}
				}
			})
			defer peers.cleanup()
			for _, peer := range []struct{ name, addr string }{{"vanilla", peers.vanilla}, {"mc-go", peers.mcgo}} {
				t.Run(peer.name, func(t *testing.T) {
					var response map[string]json.RawMessage
					if err := json.Unmarshal([]byte(fetchStatusBody(t, peer.addr)), &response); err != nil {
						t.Fatal(err)
					}
					favicon, present := response["favicon"]
					if fixture.want == "" {
						if present {
							t.Error("favicon field was present")
						}
						return
					}
					var uri string
					if err := json.Unmarshal(favicon, &uri); err != nil {
						t.Fatalf("favicon field is missing or invalid: %v", err)
					}
					want := "data:image/png;base64," + base64.StdEncoding.EncodeToString([]byte(fixture.want))
					if uri != want {
						t.Errorf("favicon data URI differs from the selected PNG: %q", uri)
					}
				})
			}
		})
	}
}
