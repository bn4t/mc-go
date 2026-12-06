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

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestServerIconWireParity(t *testing.T) {
	serverIcon := encodeServerIcon(t, 64, color.NRGBA{R: 74, G: 140, B: 190, A: 255})
	worldIcon := encodeServerIcon(t, 64, color.NRGBA{R: 175, G: 84, B: 206, A: 255})
	wrongSize := encodeServerIcon(t, 32, color.NRGBA{R: 8, A: 255})
	for _, tc := range []struct {
		name   string
		server []byte
		want   []byte
	}{
		{"server_precedence", serverIcon, serverIcon},
		{"world_fallback", nil, worldIcon},
		{"invalid_dimensions", wrongSize, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := map[string]string{"world/icon.png": string(worldIcon)}
			if tc.server != nil {
				files["server-icon.png"] = string(tc.server)
			}
			targets := requireBlackboxFiles(t, nil, files, func(s *server.Server) {
				dir := t.TempDir()
				for name, content := range files {
					path := filepath.Join(dir, name)
					if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(path, []byte(content), 0600); err != nil {
						t.Fatal(err)
					}
				}
				s.ServerDir = dir
				s.WorldDir = filepath.Join(dir, "world")
			})
			defer targets.cleanup()
			for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
				t.Run(target.name, func(t *testing.T) {
					checkStatusIcon(t, target.addr, tc.want)
					peer := openChatTestPeer(t, target.addr, "IconProbe")
					for _, p := range peer.InitialPackets() {
						if p.ID != server.IDPlayServerData {
							continue
						}
						r := bytes.NewReader(p.Data)
						if _, err := nbt.ReadUnnamed(r); err != nil {
							t.Fatal(err)
						}
						var want protocol.Buffer
						want.Bool(tc.want != nil)
						if tc.want != nil {
							want.VarInt(int32(len(tc.want)))
							want.Raw(tc.want)
						}
						if !bytes.Equal(p.Data[len(p.Data)-r.Len():], want.Bytes()) {
							t.Fatal("Play Server Data did not contain the expected optional PNG bytes")
						}
						return
					}
					t.Fatal("missing Play Server Data")
				})
			}
		})
	}
}

func checkStatusIcon(t *testing.T, addr string, want []byte) {
	t.Helper()
	conn, reader, writer := client(t, addr)
	defer conn.Close()
	if err := handshake(writer, server.NextStatus); err != nil {
		t.Fatal(err)
	}
	if err := writer.WritePacket(0, nil); err != nil {
		t.Fatal(err)
	}
	p, err := reader.ReadPacket()
	if err != nil || p.ID != 0 {
		t.Fatalf("Status reply is %#x: %v", p.ID, err)
	}
	r := protocol.NewPacketReader(p.Data)
	text, err := r.String()
	if err != nil || r.Remaining() != 0 {
		t.Fatalf("Status JSON framing: %v", err)
	}
	var data struct{ Favicon *string }
	if err := json.Unmarshal([]byte(text), &data); err != nil {
		t.Fatal(err)
	}
	if want == nil {
		if data.Favicon != nil {
			t.Fatal("unexpected Status favicon")
		}
		return
	}
	if data.Favicon == nil || *data.Favicon != "data:image/png;base64,"+base64.StdEncoding.EncodeToString(want) {
		t.Fatal("Status favicon did not contain the expected PNG bytes")
	}
}

func encodeServerIcon(t *testing.T, size int, sample color.NRGBA) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	img.SetNRGBA(1, 2, sample)
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}
