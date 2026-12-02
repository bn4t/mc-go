package blackbox

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"mc-go/internal/protocol"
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

func TestOversizedStatusFaviconParity(t *testing.T) {
	if os.Getenv(targetProp) != "" {
		t.Skip("oversized favicon parity configures an in-process mc-go server")
	}
	jar := blackboxJar(t)
	icon := statusIconFixture(t, 64, color.NRGBA{R: 211, A: 255})
	text := append([]byte("Comment\x00"), bytes.Repeat([]byte{'x'}, 26*1024)...)
	chunk := append([]byte("tEXt"), text...)
	// Insert a valid ancillary chunk before the original IEND.
	const iendSize = 12
	oversized := append([]byte(nil), icon[:len(icon)-iendSize]...)
	oversized = binary.BigEndian.AppendUint32(oversized, uint32(len(text)))
	oversized = append(oversized, chunk...)
	oversized = binary.BigEndian.AppendUint32(oversized, crc32.ChecksumIEEE(chunk))
	oversized = append(oversized, icon[len(icon)-iendSize:]...)

	port, ok := freePort()
	if !ok {
		t.Skip("loopback binds blocked in this environment")
	}
	vanilla, stop := startVanillaWithProbe(t, jar, port, nil, map[string]string{"server-icon.png": string(oversized)}, "", probeOfflineLogin)
	defer stop()
	port, ok = freePort()
	if !ok {
		t.Skip("no loopback port for mc-go")
	}
	mcgo := startMcGoWithProbe(t, port, func(s *server.Server) {
		s.ServerDir = t.TempDir()
		if err := os.WriteFile(filepath.Join(s.ServerDir, "server-icon.png"), oversized, 0o644); err != nil {
			t.Fatal(err)
		}
	}, probeOfflineLogin)

	for _, peer := range []struct{ name, addr string }{{"vanilla", vanilla}, {"mc-go", mcgo}} {
		t.Run(peer.name, func(t *testing.T) {
			conn, _, writer := client(t, peer.addr)
			defer conn.Close()
			if err := handshake(writer, server.NextStatus); err != nil {
				t.Fatal(err)
			}
			if err := writer.WritePacket(server.IDStatusRequest, nil); err != nil {
				t.Fatal(err)
			}
			var response [1]byte
			n, err := conn.Read(response[:])
			if n != 0 || (!errors.Is(err, io.EOF) && !errors.Is(err, syscall.ECONNRESET)) {
				t.Fatalf("status request read %x with error %v, want peer close without a reply", response[:n], err)
			}

			pingConn, reader, writer := client(t, peer.addr)
			defer pingConn.Close()
			if err := handshake(writer, server.NextStatus); err != nil {
				t.Fatal(err)
			}
			var ping protocol.Buffer
			ping.Long(12345)
			if err := writer.WritePacket(server.IDPingRequest, ping.Bytes()); err != nil {
				t.Fatal(err)
			}
			pong, err := reader.ReadPacket()
			if err != nil || pong.ID != server.IDPongResponse || !bytes.Equal(pong.Data, ping.Bytes()) {
				t.Fatalf("standalone ping got %#x %x, error %v", pong.ID, pong.Data, err)
			}
			openStatusPlayer(t, peer.addr, "LargeIconPlayer")
		})
	}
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
		{"oversized corrupt server icon", map[string]string{"server-icon.png": strings.Repeat("incomplete PNG", 2048)}, ""},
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
