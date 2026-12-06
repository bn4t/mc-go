package blackbox

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"testing"
	"time"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestChatSessionUpdateFramingParity(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	encode := func(pub []byte, signatureSize int) []byte {
		var body protocol.Buffer
		body.UUID([16]byte{1})
		body.Long(time.Now().Add(time.Hour).UnixMilli())
		body.VarInt(int32(len(pub)))
		body.Raw(pub)
		body.VarInt(int32(signatureSize))
		body.Raw(make([]byte, signatureSize))
		return body.Bytes()
	}
	valid := encode(der, 4096)
	invalidDER := encode([]byte{1}, 0)
	targets := requireBlackbox(t)
	defer targets.cleanup()

	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			for _, scenario := range []struct {
				name       string
				body       []byte
				wellFormed bool
			}{
				{"signature at limit", valid, true},
				{"signature past limit", encode(der, 4097), false},
				{"key past limit", encode(make([]byte, 513), 0), false},
				{"invalid key", invalidDER, false},
				{"truncated", valid[:len(valid)-1], false},
				{"trailing byte", append(encode(der, 0), 0), false},
			} {
				t.Run(scenario.name, func(t *testing.T) {
					conn, reader, writer := joinPlayBlackboxView(t, target.addr, "ChatKeyProbe", 2)
					defer conn.Close()
					if err := conn.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
						t.Fatal(err)
					}
					if err := writer.WritePacket(server.IDPlayChatSessionUpdateSB, scenario.body); err != nil {
						t.Fatal(err)
					}
					if !scenario.wellFormed {
						reply := waitForWirePacket(t, reader, server.IDPlayDisconnect)
						assertWireDisconnect(t, reader, reply.Data, false, "disconnect.genericReason")
						return
					}
					var list protocol.Buffer
					list.String("list")
					if err := writer.WritePacket(server.IDPlayChatCommandSB, list.Bytes()); err != nil {
						t.Fatal(err)
					}
					for {
						packet, err := reader.ReadPacket()
						if err != nil {
							t.Fatal(err)
						}
						if packet.ID == server.IDPlayDisconnect {
							// When the oracle can fetch its service keys, trust
							// validation rejects the fixture after it decodes.
							assertWireDisconnect(t, reader, packet.Data, false, "multiplayer.disconnect.invalid_public_key_signature")
							return
						}
						if packet.ID == server.IDPlaySystemChatCB {
							value, err := nbt.ReadUnnamed(bytes.NewReader(packet.Data))
							if err == nil && containsCommandTranslation(value, "commands.list.players") {
								return
							}
						}
					}
				})
			}
		})
	}
}
