package server

import (
	"errors"
	"io"
	"strings"
	"testing"

	"mc-go/internal/protocol"
)

func TestStatusClosesWhenResponseOverflowsString(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	// The icon URI fits by itself, but the rest of the response pushes it over.
	s.statusFavicon.uri = statusIconPrefix + strings.Repeat("A", protocol.MaxStringLen-len(statusIconPrefix)-2)
	conn, _, writer := pipePair(t, s)
	if err := sendHandshake(writer, ProtocolVersion, "localhost", 25565, NextStatus); err != nil {
		t.Fatal(err)
	}
	if err := writer.WritePacket(IDStatusRequest, nil); err != nil {
		t.Fatal(err)
	}
	var response [1]byte
	n, err := conn.Read(response[:])
	if n != 0 || !errors.Is(err, io.EOF) {
		t.Fatalf("status request read %x with error %v, want peer close without a reply", response[:n], err)
	}
}
