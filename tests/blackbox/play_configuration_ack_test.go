//go:build blackbox

package blackbox

import (
	"bytes"
	"context"
	"errors"
	"io"
	"reflect"
	"syscall"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/server"
)

const malformedConfigurationAckReason = "Internal Exception: io.netty.handler.codec.DecoderException: java.io.IOException: Packet " +
	"play/serverbound/minecraft:configuration_acknowledged (ServerboundConfigurationAcknowledgedPacket) " +
	"was larger than I expected, found 1 bytes extra whilst reading packet serverbound/minecraft:configuration_acknowledged"

func TestUnexpectedPlayConfigurationAckParity(t *testing.T) {
	targets := requireBlackboxFiles(t, map[string]string{
		"view-distance": "2", "simulation-distance": "2", "network-compression-threshold": "-1",
	}, nil, func(s *server.Server) {
		s.ViewDistance, s.SimulationDistance = 2, 2
		s.NetworkCompressionThreshold = -1
	})
	defer targets.cleanup()
	const unexpected = "Internal Exception: java.lang.IllegalStateException: Client acknowledged config, but none was requested"
	for _, endpoint := range []struct{ name, addr string }{{"official", targets.vanilla}, {"go", targets.mcgo}} {
		t.Run(endpoint.name, func(t *testing.T) {
			for _, row := range []struct {
				name, player, reason string
				body                 []byte
			}{{"empty", "UnsolicitedAck", unexpected, nil}, {"trailing", "TrailingAck", malformedConfigurationAckReason, []byte{0x7f}}} {
				t.Run(row.name, func(t *testing.T) {
					ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
					defer cancel()
					c := compactSaveOpen(t, ctx, endpoint.addr, 776, row.player)
					mixedSend(t, c, server.IDPlayConfigurationAcknowledgedSB, row.body)
					resultCtx, finish := context.WithTimeout(ctx, 10*time.Second)
					defer finish()
					packet, err := c.WaitPacket(resultCtx, func(packet conformance.Packet) bool {
						return packet.ID == server.LatestVersion().IDs.PlayDisconnect
					})
					if err != nil {
						t.Fatalf("ack body %x did not get Play Disconnect: %v", row.body, err)
					}
					checkConfigurationAckDisconnectReason(t, packet.Data, row.reason)
					next, err := c.ReadPacket(resultCtx)
					if !errors.Is(err, io.EOF) && !errors.Is(err, syscall.ECONNRESET) {
						t.Fatalf("ack body %x after Play Disconnect = %#x, %v, want peer closure", row.body, next.ID, err)
					}
					t.Logf("ack body %x Play Disconnect followed by %v", row.body, err)
				})
			}
		})
	}
}

func checkConfigurationAckDisconnectReason(t *testing.T, data []byte, message string) {
	t.Helper()
	reader := bytes.NewReader(data)
	reason, err := nbt.ReadUnnamed(reader)
	want := map[string]any{
		"translate": "disconnect.genericReason",
		"with":      nbt.List{Elem: nbt.TagString, Items: []any{message}},
	}
	if err != nil || reader.Len() != 0 || !reflect.DeepEqual(reason, want) {
		t.Fatalf("Configuration acknowledgment disconnect = %#v, %v, want %#v", reason, err, want)
	}
}
