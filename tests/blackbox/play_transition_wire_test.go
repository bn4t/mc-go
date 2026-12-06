package blackbox

import (
	"context"
	"strconv"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/server"
)

func TestInvalidPlayTransitionParity(t *testing.T) {
	tg := requireBlackbox(t)
	defer tg.cleanup()

	cases := []struct {
		name string
		id   int32
		body []byte
	}{
		{"unsolicited_configuration_ack", server.IDPlayConfigurationAcknowledgedSB, nil},
		{"configuration_ack_trailing", server.IDPlayConfigurationAcknowledgedSB, []byte{0}},
		{"unregistered_play_id", 0x7f, nil},
	}
	for _, target := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			for i, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					peer, err := conformance.OpenPlay(t.Context(), conformance.Config{
						Endpoint: target.addr, Protocol: server.ProtocolVersion,
						Username: "PlayTransition" + strconv.Itoa(i), Timeout: 15 * time.Second,
					})
					if err != nil {
						t.Fatal(err)
					}
					defer peer.Close()
					if err := peer.SendPacket(tc.id, tc.body); err != nil {
						t.Fatal(err)
					}
					ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
					defer cancel()
					p, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool {
						return p.ID == server.IDPlayDisconnect || p.ID == server.IDPlayStartConfiguration
					})
					if err != nil {
						t.Fatalf("waiting for Play Disconnect: %v", err)
					}
					assertPlayDecodeDisconnect(t, ctx, peer, p)
				})
			}
		})
	}
}
