package blackbox

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"syscall"
	"testing"
	"time"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestUnsolicitedResourcePackResponseParity(t *testing.T) {
	response := func(action int32) []byte {
		var body protocol.Buffer
		body.UUID([16]byte{1})
		body.VarInt(action)
		return body.Bytes()
	}
	testCommonPackets(t, []commonPacketCase{
		{"accepted", server.IDConfigResourcePackSB, server.IDPlayResourcePackSB, response(3), true, 0},
		{"downloaded", server.IDConfigResourcePackSB, server.IDPlayResourcePackSB, response(4), true, 0},
		{"success", server.IDConfigResourcePackSB, server.IDPlayResourcePackSB, response(0), true, 0},
		{"declined", server.IDConfigResourcePackSB, server.IDPlayResourcePackSB, response(1), true, 0},
		{"failed download", server.IDConfigResourcePackSB, server.IDPlayResourcePackSB, response(2), true, 0},
		{"invalid URL", server.IDConfigResourcePackSB, server.IDPlayResourcePackSB, response(5), true, 0},
		{"failed reload", server.IDConfigResourcePackSB, server.IDPlayResourcePackSB, response(6), true, 0},
		{"discarded", server.IDConfigResourcePackSB, server.IDPlayResourcePackSB, response(7), true, 0},
		{"unknown action", server.IDConfigResourcePackSB, server.IDPlayResourcePackSB, response(8), false, 0},
		{"trailing data", server.IDConfigResourcePackSB, server.IDPlayResourcePackSB, append(response(0), 0), false, 1},
		{"missing body", server.IDConfigResourcePackSB, server.IDPlayResourcePackSB, nil, false, 0},
		{"short UUID", server.IDConfigResourcePackSB, server.IDPlayResourcePackSB, make([]byte, 15), false, 0},
		{"missing action", server.IDConfigResourcePackSB, server.IDPlayResourcePackSB, make([]byte, 16), false, 0},
		{"incomplete action", server.IDConfigResourcePackSB, server.IDPlayResourcePackSB, response(128)[:17], false, 0},
		{"negative action", server.IDConfigResourcePackSB, server.IDPlayResourcePackSB, response(-1), false, 0},
		{"two trailing bytes", server.IDConfigResourcePackSB, server.IDPlayResourcePackSB, append(response(0), 0, 0), false, 2},
	})
}

func TestRequiredResourcePackDeclinePhaseParity(t *testing.T) {
	properties := map[string]string{
		"resource-pack":         "https://example.invalid/pack.zip",
		"require-resource-pack": "true",
	}
	targets := requireBlackboxCfg(t, properties, func(s *server.Server) {
		applyHandshakeFixtureProperties(t, s, "resource-pack="+properties["resource-pack"]+"\nrequire-resource-pack=true")
	})
	defer targets.cleanup()

	var decline protocol.Buffer
	decline.UUID([16]byte{1})
	decline.VarInt(1)
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		for _, phase := range []string{"configuration", "after_finish", "play"} {
			t.Run(target.name+"/"+phase, func(t *testing.T) {
				conn, reader, writer := loginStart(t, target.addr, "RequiredProbe")
				defer conn.Close()
				readLoginSuccess(t, reader, writer, target.name)
				if err := writer.WritePacket(server.IDLoginAcknowledged, nil); err != nil {
					t.Fatal(err)
				}
				scanConfigForKnownPacks(t, target.name, reader)
				if phase != "configuration" {
					sendKnownPacks(t, writer, "26.2")
					pack := waitForWirePacket(t, reader, server.IDConfigResourcePackPush)
					packID, err := protocol.NewPacketReader(pack.Data).UUID()
					if err != nil {
						t.Fatal(err)
					}
					var loaded protocol.Buffer
					loaded.UUID(packID)
					loaded.VarInt(0)
					if err := writer.WritePacket(server.IDConfigResourcePackSB, loaded.Bytes()); err != nil {
						t.Fatal(err)
					}
					receiveFinishConfiguration(t, reader)
				}
				id, disconnect := int32(server.IDConfigResourcePackSB), int32(server.IDConfigDisconnect)
				if phase == "play" {
					if err := writer.WritePacket(server.IDConfigFinishAck, nil); err != nil {
						t.Fatal(err)
					}
					waitForWirePacket(t, reader, server.IDPlayJoinGame)
					id, disconnect = server.IDPlayResourcePackSB, server.IDPlayDisconnect
				}
				if err := conn.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
					t.Fatal(err)
				}
				if err := writer.WritePacket(id, decline.Bytes()); err != nil {
					t.Fatal(err)
				}
				if phase == "after_finish" {
					packet, err := reader.ReadPacket()
					if !errors.Is(err, io.EOF) && !errors.Is(err, syscall.ECONNRESET) {
						t.Fatalf("want connection close after Finish, got packet %#x, %v", packet.ID, err)
					}
					return
				}
				packet := waitForWirePacket(t, reader, disconnect)
				assertWireDisconnect(t, reader, packet.Data, false, "multiplayer.requiredTexturePrompt.disconnect")
			})
		}
	}
}

func TestConfigurationResourcePackParity(t *testing.T) {
	const packURL = "https://example.invalid/mcgo-pack.zip"
	const packHash = "0123456789012345678901234567890123456789"
	const packID = "01234567-89ab-cdef-0123-456789abcdef"
	const prompt = "Pack verification"
	properties := map[string]string{
		"resource-pack":         packURL,
		"resource-pack-sha1":    packHash,
		"resource-pack-id":      packID,
		"resource-pack-prompt":  `{"text":"Pack verification"}`,
		"require-resource-pack": "true",
	}
	targets := requireBlackboxCfg(t, properties, func(s *server.Server) {
		var settings strings.Builder
		for key, value := range properties {
			settings.WriteString(key + "=" + value + "\n")
		}
		applyHandshakeFixtureProperties(t, s, settings.String())
	})
	defer targets.cleanup()

	for _, target := range []struct{ name, address string }{
		{"vanilla", targets.vanilla},
		{"mc-go", targets.mcgo},
	} {
		t.Run(target.name, func(t *testing.T) {
			for _, scenario := range []string{"success", "decline"} {
				t.Run(scenario, func(t *testing.T) {
					conn, reader, writer := loginStart(t, target.address, "PackWire")
					defer conn.Close()
					readLoginSuccess(t, reader, writer, target.address)
					if err := writer.WritePacket(server.IDLoginAcknowledged, nil); err != nil {
						t.Fatal(err)
					}
					sendKnownPacks(t, writer, "99.9-test")
					var packet protocol.Packet
					var err error
					for {
						packet, err = reader.ReadPacket()
						if err != nil {
							t.Fatalf("waiting for resource pack: %v", err)
						}
						if packet.ID == server.IDConfigFinish {
							t.Fatal("configuration finished before a resource pack was offered")
						}
						if packet.ID == server.IDConfigResourcePackPush {
							break
						}
					}
					body := protocol.NewPacketReader(packet.Data)
					id, err := body.UUID()
					if err != nil || server.DashUUID(id) != packID {
						t.Fatalf("pack id = %x, %v", id, err)
					}
					url, err := body.String()
					if err != nil || url != packURL {
						t.Fatalf("pack URL = %q, %v", url, err)
					}
					hash, err := body.String()
					if err != nil || hash != packHash {
						t.Fatalf("pack hash = %q, %v", hash, err)
					}
					required, err := body.Bool()
					if err != nil || !required {
						t.Fatalf("pack required = %v, %v", required, err)
					}
					hasPrompt, err := body.Bool()
					if err != nil || !hasPrompt {
						t.Fatalf("pack prompt present = %v, %v", hasPrompt, err)
					}
					rest, err := body.Read(body.Remaining())
					if err != nil {
						t.Fatal(err)
					}
					promptBody := bytes.NewReader(rest)
					value, err := nbt.ReadUnnamed(promptBody)
					if err != nil || value != prompt || promptBody.Len() != 0 {
						t.Fatalf("pack prompt = %#v, %v", value, err)
					}
					reply := func(action int32) {
						var body protocol.Buffer
						body.UUID(id)
						body.VarInt(action)
						if err := writer.WritePacket(server.IDConfigResourcePackSB, body.Bytes()); err != nil {
							t.Fatal(err)
						}
					}
					if scenario == "success" {
						if err := conn.SetDeadline(time.Now().Add(24 * time.Second)); err != nil {
							t.Fatal(err)
						}
						reply(3) // accepted
						reply(4) // downloaded
						packet, err := reader.ReadPacket()
						if err != nil || packet.ID != server.IDConfigKeepAliveCB || len(packet.Data) != 8 {
							t.Fatalf("want keepalive while configuration waits for the pack, got %#x/%d, %v", packet.ID, len(packet.Data), err)
						}
						if err := writer.WritePacket(server.IDConfigKeepAliveSB, packet.Data); err != nil {
							t.Fatal(err)
						}
						reply(0) // successfully loaded
						receiveFinishConfiguration(t, reader)
						if err := writer.WritePacket(server.IDConfigFinishAck, nil); err != nil {
							t.Fatal(err)
						}
						drainToJoinBlackbox(t, target.name, reader)
						return
					}
					reply(1) // declined
					packet, err = reader.ReadPacket()
					if err != nil || packet.ID != server.IDConfigDisconnect {
						t.Fatalf("want Configuration Disconnect, got %#x, %v", packet.ID, err)
					}
					payload := bytes.NewReader(packet.Data)
					root, err := nbt.ReadUnnamed(payload)
					reason, _ := root.(map[string]any)
					if err != nil || payload.Len() != 0 || reason["translate"] != "multiplayer.requiredTexturePrompt.disconnect" {
						t.Fatalf("invalid required-pack disconnect: %#v, %v", root, err)
					}
					if packet, err = reader.ReadPacket(); !errors.Is(err, io.EOF) && !errors.Is(err, syscall.ECONNRESET) {
						t.Fatalf("want close after Configuration Disconnect, got %#x, %v", packet.ID, err)
					}
				})
			}
		})
	}
}
