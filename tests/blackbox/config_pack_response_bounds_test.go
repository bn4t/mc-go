//go:build blackbox

package blackbox

import (
	"bytes"
	"errors"
	"io"
	"reflect"
	"strings"
	"testing"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestJavaConfigurationPackResponseBoundsParity(t *testing.T) {
	const packID = "13572468-2468-1357-8abc-fedcba098765"
	props := map[string]string{
		"resource-pack": resourcePackProbeURL, "resource-pack-sha1": resourcePackProbeSHA1,
		"require-resource-pack": "true", "resource-pack-id": packID,
		"view-distance": "2", "simulation-distance": "2", "network-compression-threshold": "-1",
	}
	var settings strings.Builder
	for key, value := range props {
		settings.WriteString(key + "=" + value + "\n")
	}
	targets := requireBlackboxCfg(t, props, blackboxProperties(t, settings.String()))
	defer targets.cleanup()

	const invalidAction = "Internal Exception: io.netty.handler.codec.DecoderException: Failed to decode packet 'serverbound/minecraft:resource_pack'"
	const trailingByte = "Internal Exception: io.netty.handler.codec.DecoderException: java.io.IOException: " +
		"Packet configuration/serverbound/minecraft:resource_pack (ServerboundResourcePackPacket) " +
		"was larger than I expected, found 1 bytes extra whilst reading packet serverbound/minecraft:resource_pack"
	cases := []struct {
		name        string
		action      int32
		wrongID     bool
		trailing    bool
		translation string
		diagnostic  string
	}{
		{name: "PackLoaded", action: resourcePackLoaded},
		{name: "PackWrongUUID", action: resourcePackDeclined, wrongID: true, translation: "multiplayer.requiredTexturePrompt.disconnect"},
		{name: "PackPastEnum", action: 8, translation: "disconnect.genericReason", diagnostic: invalidAction},
		{name: "PackNegative", action: -1, translation: "disconnect.genericReason", diagnostic: invalidAction},
		{name: "PackTrailing", action: resourcePackLoaded, trailing: true, translation: "disconnect.genericReason", diagnostic: trailingByte},
	}
	for _, target := range []struct{ name, addr string }{{"official", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			for _, row := range cases {
				t.Run(row.name, func(t *testing.T) {
					c, pr, pw, offer := openResourcePackConfiguration(t, target.addr, row.name)
					defer c.Close()
					id, err := protocol.NewPacketReader(offer.Data).UUID()
					if err != nil || server.DashUUID(id) != packID {
						t.Fatalf("push ID %s with error %v, want %s", server.DashUUID(id), err, packID)
					}
					if row.wrongID {
						id[0] ^= 0xff
					}
					var response protocol.Buffer
					response.UUID(id)
					response.VarInt(row.action)
					if row.trailing {
						response.Byte(0)
					}
					peer := playSession{conn: c, pr: pr, pw: pw}
					appearanceWrite(t, peer, server.IDConfigResourcePack, response.Bytes())
					packet, err := readCapacityConfiguration(peer, false, nil)
					if err != nil {
						t.Fatalf("after resource pack response %x: %v", response.Bytes(), err)
					}
					if row.translation == "" {
						if packet.ID != server.IDConfigFinish {
							t.Fatalf("valid response received %#x, want Finish Configuration", packet.ID)
						}
						appearanceWrite(t, peer, server.IDConfigFinishAck, nil)
						if readCapacityPlay(t, peer, row.name) == 0 {
							t.Fatal("valid resource pack response failed to reach Play")
						}
						visibilityPing(t, peer, 9832, nil)
						return
					}
					if packet.ID != server.IDConfigDisconnect {
						t.Fatalf("response %x received %#x, want Configuration Disconnect", response.Bytes(), packet.ID)
					}
					r := bytes.NewReader(packet.Data)
					body, err := nbt.ReadUnnamed(r)
					want := map[string]any{"translate": row.translation}
					if row.diagnostic != "" {
						want["with"] = nbt.List{Elem: nbt.TagString, Items: []any{row.diagnostic}}
					}
					if err != nil || r.Len() != 0 || !reflect.DeepEqual(body, want) {
						t.Fatalf("Configuration Disconnect = %#v, err %v, want %#v", body, err, want)
					}
					if next, err := pr.ReadPacket(); !errors.Is(err, io.EOF) {
						t.Fatalf("after Configuration Disconnect got %#x, error %v, want EOF", next.ID, err)
					}
					t.Logf("resource pack response %x received typed Configuration Disconnect %x and EOF", response.Bytes(), packet.Data)
				})
			}
		})
	}
}
