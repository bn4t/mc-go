//go:build blackbox

package blackbox

import (
	"bytes"
	"context"
	"reflect"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/server"
)

// TestClientTickEndBodyParity pins the valid empty frame boundary and
// decoder rejection of a trailing byte.
func TestClientTickEndBodyParity(t *testing.T) {
	const emptyName, trailingName = "TickEndBodyOK", "TickEndBodyTail"
	targets := requireBlackboxFiles(t,
		map[string]string{"view-distance": "2", "simulation-distance": "2"},
		map[string]string{"ops.json": opsJSONFor(emptyName, trailingName)},
		func(s *server.Server) {
			s.ViewDistance, s.SimulationDistance = 2, 2
			s.OpsRequired = true
			s.SetOpLevel(emptyName, 4)
			s.SetOpLevel(trailingName, 4)
		})
	defer targets.cleanup()

	for _, endpoint := range []struct{ name, addr string }{
		{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo},
	} {
		t.Run(endpoint.name, func(t *testing.T) {
			for _, trial := range []struct {
				name, player string
				body         []byte
			}{
				{"empty", emptyName, nil},
				{"one_trailing_byte", trailingName, []byte{0x7f}},
			} {
				t.Run(trial.name, func(t *testing.T) {
					ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
					defer cancel()
					client := compactSaveOpen(t, ctx, endpoint.addr, 776, trial.player)
					defer client.Close()
					ready, done := context.WithTimeout(ctx, 15*time.Second)
					defer done()
					if err := compactSaveFence(ready, client, "tick-end-body-admitted-"+trial.name, nil); err != nil {
						t.Fatalf("admission fence: %v", err)
					}
					checkClientTickEndBody(t, ctx, client, trial.body)
				})
			}
		})
	}
}

const trailingClientTickEndReason = "Internal Exception: io.netty.handler.codec.DecoderException: java.io.IOException: Packet " +
	"play/serverbound/minecraft:client_tick_end (ServerboundClientTickEndPacket) " +
	"was larger than I expected, found 1 bytes extra whilst reading packet serverbound/minecraft:client_tick_end"

func checkClientTickEndBody(t *testing.T, ctx context.Context, client *conformance.PlayClient, body []byte) {
	t.Helper()
	if err := client.SendPacket(server.IDPlayClientTickEndSB, body); err != nil {
		t.Fatal(err)
	}
	const marker = "tick-end-body-later-owner"
	writeErr := client.Command("tellraw @s \"" + marker + "\"")
	trailing := len(body) != 0
	if !trailing && writeErr != nil {
		t.Fatalf("owner command after empty Client Tick End: %v", writeErr)
	}

	read, done := context.WithTimeout(ctx, 5*time.Second)
	defer done()
	var receipt, disconnect bool
	for {
		packet, err := client.ReadPacket(read)
		if err != nil {
			if !trailing || !disconnect || !loginBodyPeerClosed(err) {
				t.Fatalf("Client Tick End body %x: owner receipt=%t, Play Disconnect=%t, read=%v, following write=%v",
					body, receipt, disconnect, err, writeErr)
			}
			if receipt {
				t.Error("owner command replied after the malformed Client Tick End")
			}
			t.Logf("trailing Client Tick End byte produced typed Play Disconnect followed by peer closure (%v)", err)
			return
		}
		if packet.ID == server.IDPlayDisconnect {
			reader := bytes.NewReader(packet.Data)
			reason, decodeErr := nbt.ReadUnnamed(reader)
			if !trailing {
				t.Fatalf("empty Client Tick End produced Play Disconnect: %#v, error %v", reason, decodeErr)
			}
			want := map[string]any{
				"translate": "disconnect.genericReason",
				"with":      nbt.List{Elem: nbt.TagString, Items: []any{trailingClientTickEndReason}},
			}
			if disconnect || decodeErr != nil || reader.Len() != 0 || !reflect.DeepEqual(reason, want) {
				t.Errorf("Client Tick End Play Disconnect after prior=%t: reason=%#v, error=%v, trailing=%d, want %#v",
					disconnect, reason, decodeErr, reader.Len(), want)
			}
			disconnect = true
			continue
		}
		if compactSaveLiteralToken(packet, marker) {
			receipt = true
			if !trailing {
				t.Log("empty Client Tick End received its following owner receipt")
				return
			}
		}
	}
}
