package blackbox

import (
	"fmt"
	"strings"
	"testing"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestKnownPacksReplyBoundsParity(t *testing.T) {
	targets := requireBlackbox(t)
	defer targets.cleanup()
	const decoder = "Internal Exception: io.netty.handler.codec.DecoderException: "
	const packetName = "serverbound/minecraft:select_known_packs"
	const failedDecode = decoder + "Failed to decode packet '" + packetName + "'"
	trailing := func(count int) string {
		return fmt.Sprintf(decoder+"java.io.IOException: Packet configuration/"+packetName+
			" (ServerboundSelectKnownPacks) was larger than I expected, found %d bytes extra whilst reading packet "+packetName, count)
	}
	var overlong protocol.Buffer
	overlong.VarInt(1)
	overlong.String("minecraft")
	overlong.String("core")
	overlong.String(strings.Repeat("x", 32768))
	cases := []struct {
		name string
		body []byte
		want string
	}{
		{"below-limit", unmatchedKnownPacks(63), ""},
		{"at-limit", unmatchedKnownPacks(64), ""},
		{"past-limit", unmatchedKnownPacks(65), failedDecode},
		{"overlong-version", overlong.Bytes(), failedDecode},
		{"trailing-one-byte", []byte{0, 0}, trailing(1)},
		{"trailing-two-bytes", []byte{0, 0, 0}, trailing(2)},
	}
	for _, endpoint := range []struct{ name, addr string }{
		{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo},
	} {
		for i, row := range cases {
			t.Run(endpoint.name+"/"+row.name, func(t *testing.T) {
				conn, reader, writer := loginStart(t, endpoint.addr, fmt.Sprintf("PackBounds%d", i))
				defer conn.Close()
				readLoginSuccess(t, reader, writer, endpoint.name)
				if err := writer.WritePacket(server.IDLoginAcknowledged, nil); err != nil {
					t.Fatal(err)
				}
				scanConfigForKnownPacks(t, endpoint.name, reader)
				if err := writer.WritePacket(server.IDConfigKnownPacks, row.body); err != nil {
					t.Fatal(err)
				}
				if row.want != "" {
					reply, err := reader.ReadPacket()
					if err != nil || reply.ID != server.IDConfigDisconnect {
						t.Fatalf("first response %#x, %v, want Configuration Disconnect", reply.ID, err)
					}
					reason := assertWireDisconnect(t, reader, reply.Data, false, "disconnect.genericReason")
					args, ok := reason["with"].(nbt.List)
					if len(reason) != 2 || !ok || args.Elem != nbt.TagString || len(args.Items) != 1 || args.Items[0] != row.want {
						t.Errorf("Disconnect reason = %#v, want one detail %q", reason, row.want)
					}
					t.Logf("Configuration Disconnect before registries: %#v", reason)
					return
				}
				checkUnmatchedKnownPacksJoin(t, reader, writer)
			})
		}
	}
}

func unmatchedKnownPacks(count int) []byte {
	var body protocol.Buffer
	body.VarInt(int32(count))
	for i := range count {
		body.String("fixture")
		body.String(fmt.Sprintf("pack_%d", i))
		body.String("1")
	}
	return body.Bytes()
}

func checkUnmatchedKnownPacksJoin(t *testing.T, reader *protocol.Reader, writer *protocol.Writer) {
	t.Helper()
	var registries int
	for {
		reply, err := reader.ReadPacket()
		if err != nil {
			t.Fatal(err)
		}
		switch reply.ID {
		case server.IDConfigRegistryData:
			registries++
			shape := readRegistryWireShape(t, reply.Data)
			for _, entry := range shape.entries {
				if !entry.inline {
					t.Errorf("unmatched pack omitted %s/%s", shape.key, entry.name)
				}
			}
		case server.IDConfigDisconnect:
			t.Fatalf("unexpected Configuration Disconnect: %x", reply.Data)
		case server.IDConfigFinish:
			if registries != 29 || len(reply.Data) != 0 {
				t.Fatalf("Finish body %x after %d registries, want empty Finish after 29 registries", reply.Data, registries)
			}
			if err := writer.WritePacket(server.IDConfigFinishAck, nil); err != nil {
				t.Fatal(err)
			}
			waitForWirePacket(t, reader, server.IDPlayJoinGame)
			t.Logf("Join Game after %d inline registries", registries)
			return
		}
	}
}
