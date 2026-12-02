package server

import (
	"encoding/json"
	"testing"

	"mc-go/internal/protocol"
)

func TestStatusHandshakeKeepsPublishedRoster(t *testing.T) {
	s := simulationTestServer(t)
	t.Cleanup(s.Stop)
	_, heldReader, heldWriter := pipePair(t, s)
	if err := sendHandshake(heldWriter, ProtocolVersion, "localhost", 25565, NextStatus); err != nil {
		t.Fatal(err)
	}
	awaitPlayerAction(t, func() bool {
		entered := false
		s.sessions.Range(func(_, value any) bool {
			entered = value.(*Session).state.Load() == StateStatus
			return !entered
		})
		return entered
	})

	enforceSession(t, s, "LaterPlayer")
	_, freshReader, freshWriter := pipePair(t, s)
	if err := sendHandshake(freshWriter, ProtocolVersion, "localhost", 25565, NextStatus); err != nil {
		t.Fatal(err)
	}
	check := func(reader *protocol.Reader, writer *protocol.Writer, want int) {
		t.Helper()
		if err := writer.WritePacket(IDStatusRequest, nil); err != nil {
			t.Fatal(err)
		}
		packet, err := reader.ReadPacket()
		if err != nil || packet.ID != IDStatusResponse {
			t.Fatalf("status packet = %#x, error %v", packet.ID, err)
		}
		body, err := protocol.NewPacketReader(packet.Data).String()
		if err != nil {
			t.Fatal(err)
		}
		var response statusResponse
		if err := json.Unmarshal([]byte(body), &response); err != nil {
			t.Fatal(err)
		}
		if got := response.Players; got.Online != want || len(got.Sample) != want {
			t.Fatalf("status roster = %+v, want %d players", got, want)
		}
	}
	check(freshReader, freshWriter, 1)
	check(heldReader, heldWriter, 0)
}
