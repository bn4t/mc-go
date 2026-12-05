package blackbox

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestConfigurationCodeOfConductParity(t *testing.T) {
	properties := map[string]string{"enable-code-of-conduct": "true"}
	files := map[string]string{
		"codeofconduct/DE_DE.txt": "§aLokale Regeln\r\nZweite Zeile\r\n",
		"codeofconduct/en_us.txt": "Server rules\nRead before joining.\n",
	}
	targets := requireBlackboxFiles(t, properties, files, func(s *server.Server) {
		dir := t.TempDir()
		for name, body := range files {
			path := filepath.Join(dir, name)
			if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(body), 0600); err != nil {
				t.Fatal(err)
			}
		}
		applyHandshakeFixturePropertiesInDir(t, s, dir, "enable-code-of-conduct=true")
	})
	defer targets.cleanup()
	for _, target := range []struct{ name, address string }{
		{"vanilla", targets.vanilla},
		{"mc-go", targets.mcgo},
	} {
		t.Run(target.name, func(t *testing.T) {
			for _, scenario := range []struct {
				name, locale, text string
				wait, malformed    bool
			}{
				{name: "localized", locale: "de_DE", text: "Lokale Regeln\nZweite Zeile", wait: true},
				{name: "fallback", locale: "fr_FR", text: "Server rules\nRead before joining."},
				{name: "invalid acknowledgment", locale: "en_US", text: "Server rules\nRead before joining.", malformed: true},
			} {
				t.Run(scenario.name, func(t *testing.T) {
					conn, reader, writer := loginStart(t, target.address, "ConductWire")
					defer conn.Close()
					readLoginSuccess(t, reader, writer, target.address)
					if err := writer.WritePacket(server.IDLoginAcknowledged, nil); err != nil {
						t.Fatal(err)
					}
					var info protocol.Buffer
					info.String(scenario.locale)
					info.Byte(2)
					info.VarInt(0)
					info.Bool(true)
					info.Byte(0x7f)
					info.VarInt(1)
					info.Bool(false)
					info.Bool(true)
					info.VarInt(0)
					if err := writer.WritePacket(server.IDConfigClientInformation, info.Bytes()); err != nil {
						t.Fatal(err)
					}
					sendKnownPacks(t, writer, "99.9-test")
					for {
						packet, err := reader.ReadPacket()
						if err != nil {
							t.Fatalf("waiting for Code of Conduct: %v", err)
						}
						if packet.ID == server.IDConfigFinish {
							t.Fatal("configuration finished without offering the code of conduct")
						}
						if packet.ID == server.IDConfigCodeOfConduct {
							body := protocol.NewPacketReader(packet.Data)
							text, err := body.String()
							if err != nil || body.Remaining() != 0 || text != scenario.text {
								t.Fatalf("conduct text = %q, %v", text, err)
							}
							break
						}
					}
					if scenario.wait {
						if err := conn.SetDeadline(time.Now().Add(24 * time.Second)); err != nil {
							t.Fatal(err)
						}
						packet, err := reader.ReadPacket()
						if err != nil || packet.ID != server.IDConfigKeepAliveCB || len(packet.Data) != 8 {
							t.Fatalf("want keepalive while acceptance is pending, got %#x/%d, %v", packet.ID, len(packet.Data), err)
						}
						if err := writer.WritePacket(server.IDConfigKeepAliveSB, packet.Data); err != nil {
							t.Fatal(err)
						}
					}
					var acknowledgment []byte
					if scenario.malformed {
						acknowledgment = []byte{0}
					}
					if err := writer.WritePacket(server.IDConfigAcceptCodeOfConduct, acknowledgment); err != nil {
						t.Fatal(err)
					}
					if scenario.malformed {
						reply, err := reader.ReadPacket()
						if err != nil || reply.ID != server.IDConfigDisconnect {
							t.Fatalf("want Configuration Disconnect, got %#x, %v", reply.ID, err)
						}
						payload := bytes.NewReader(reply.Data)
						root, err := nbt.ReadUnnamed(payload)
						reason, _ := root.(map[string]any)
						if err != nil || payload.Len() != 0 || reason["translate"] != "disconnect.genericReason" {
							t.Fatalf("invalid Configuration Disconnect component: %#v, %v", root, err)
						}
						if reply, err = reader.ReadPacket(); !errors.Is(err, io.EOF) && !errors.Is(err, syscall.ECONNRESET) {
							t.Fatalf("want close after Configuration Disconnect, got %#x, %v", reply.ID, err)
						}
						return
					}
					receiveFinishConfiguration(t, reader)
					if err := writer.WritePacket(server.IDConfigFinishAck, nil); err != nil {
						t.Fatal(err)
					}
					drainToJoinBlackbox(t, target.name, reader)
				})
			}
		})
	}
}
