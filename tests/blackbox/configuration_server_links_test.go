package blackbox

import (
	"bytes"
	"errors"
	"io"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestConfigurationServerLinksParity(t *testing.T) {
	const key = "bug-report-link"
	const prefix = "https://example.invalid/"
	const configured = prefix + "bugs?source=server&view=java"
	const absolutePath = "HtTp:/issues"
	maxLength := prefix + strings.Repeat("a", 32766-len(prefix)) + "界"
	for _, scenario := range []struct {
		name, setting, link string
		disconnect          bool
	}{
		{"configured", configured, configured, false},
		{"blank", "", "", false},
		{"malformed", prefix + "%GG", "", false},
		{"absolute-path", absolutePath, absolutePath, false},
		{"max-length", maxLength, maxLength, false},
		{"over-limit", maxLength + "a", "", true},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			targets := requireBlackboxCfg(t, map[string]string{
				key:                   scenario.setting,
				"view-distance":       "2",
				"simulation-distance": "2",
			}, blackboxProperties(t, key+"="+scenario.setting+"\nview-distance=2\nsimulation-distance=2\n"))
			defer targets.cleanup()
			for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
				t.Run(target.name, func(t *testing.T) {
					checkConfigurationServerLinks(t, target.addr, scenario.link, scenario.disconnect)
				})
			}
		})
	}
}

func checkConfigurationServerLinks(t *testing.T, addr, wantLink string, disconnect bool) {
	t.Helper()
	const (
		serverLinksID = 0x10
		pingID        = 0x05
	)
	conn, reader, writer := loginStart(t, addr, "ServerLinksProbe")
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(45 * time.Second)); err != nil {
		t.Fatal(err)
	}
	readLoginSuccess(t, reader, writer, addr)
	send := func(id int32, body []byte) {
		t.Helper()
		if err := writer.WritePacket(id, body); err != nil {
			t.Fatalf("sending packet %#x: %v", id, err)
		}
	}
	send(server.IDLoginAcknowledged, nil)

	brand, err := reader.ReadPacket()
	if err != nil || brand.ID != server.IDConfigPluginMessageCB {
		t.Fatalf("first Configuration frame = %#x, want Brand, error %v", brand.ID, err)
	}
	if disconnect {
		checkOverlongServerLinkDisconnect(t, reader)
		return
	}
	send(server.IDConfigClientInformation, clientInformationBody(2))
	opening := []int32{server.IDConfigFeatureFlags, server.IDConfigKnownPacksCB}
	if wantLink != "" {
		opening = append([]int32{serverLinksID}, opening...)
	}
	for i, id := range opening {
		packet, err := reader.ReadPacket()
		if err != nil || packet.ID != id {
			t.Fatalf("Configuration frame %d = %#x, want %#x, error %v", i, packet.ID, id, err)
		}
		if packet.ID == serverLinksID {
			r := protocol.NewPacketReader(packet.Data)
			count, countErr := r.VarInt()
			builtIn, labelErr := r.Byte()
			kind, kindErr := r.VarInt()
			length, lengthErr := r.VarInt()
			link, linkErr := r.Read(r.Remaining())
			if countErr != nil || labelErr != nil || kindErr != nil || lengthErr != nil || linkErr != nil ||
				count != 1 || builtIn != 1 || kind != 0 || int(length) != len(link) || string(link) != wantLink {
				t.Fatalf("Server Links count=%d label=%d kind=%d, lengths=%d/%d/%d, link matches=%t, errors=%v/%v/%v/%v/%v",
					count, builtIn, kind, length, len(link), len(wantLink), string(link) == wantLink,
					countErr, labelErr, kindErr, lengthErr, linkErr)
			}
		}
	}
	sendKnownPacks(t, writer, "26.2")
	for range 128 {
		packet, err := reader.ReadPacket()
		if err != nil {
			t.Fatalf("Configuration read: %v", err)
		}
		switch packet.ID {
		case serverLinksID:
			t.Fatalf("unexpected Server Links after Known Packs: %x", packet.Data)
		case server.IDConfigKeepAliveCB:
			if len(packet.Data) != 8 {
				t.Fatalf("Configuration Keep Alive body = %x", packet.Data)
			}
			send(server.IDConfigKeepAliveSB, packet.Data)
		case pingID:
			if len(packet.Data) != 4 {
				t.Fatalf("Configuration Ping body = %x", packet.Data)
			}
			send(server.IDConfigPongSB, packet.Data)
		case server.IDConfigDisconnect:
			t.Fatalf("Configuration Disconnect body = %x", packet.Data)
		case server.IDConfigFinish:
			if len(packet.Data) != 0 {
				t.Fatalf("Finish Configuration body = %x", packet.Data)
			}
			send(server.IDConfigFinishAck, nil)
			drainToJoinBlackbox(t, addr, reader)
			return
		}
	}
	t.Fatal("Finish Configuration missing")
}

func checkOverlongServerLinkDisconnect(t *testing.T, reader *protocol.Reader) {
	t.Helper()
	packet, err := reader.ReadPacket()
	if err != nil || packet.ID != server.IDConfigDisconnect {
		t.Fatalf("Configuration frame after Brand = %#x, want Disconnect, error %v", packet.ID, err)
	}
	const reason = "Internal Exception: io.netty.handler.codec.EncoderException: Failed to encode packet 'clientbound/minecraft:server_links'"
	want := map[string]any{
		"translate": "disconnect.genericReason",
		"with":      nbt.List{Elem: nbt.TagString, Items: []any{reason}},
	}
	body := bytes.NewReader(packet.Data)
	value, err := nbt.ReadUnnamed(body)
	if err != nil || body.Len() != 0 || !reflect.DeepEqual(value, want) {
		t.Fatalf("Configuration disconnect reason = %#v, trailing %d, error %v", value, body.Len(), err)
	}
	packet, err = reader.ReadPacket()
	if !errors.Is(err, io.EOF) && !errors.Is(err, syscall.ECONNRESET) {
		t.Fatalf("expected peer close after Configuration Disconnect, received %#x, error %v", packet.ID, err)
	}
}
