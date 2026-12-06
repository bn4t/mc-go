package conformance

import (
	"bytes"
	"net"
	"testing"
	"time"
)

func TestWireReadInflatedFrameAboveEncodedLimit(t *testing.T) {
	receive, send := net.Pipe()
	defer receive.Close()
	defer send.Close()
	if err := receive.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	body := bytes.Repeat([]byte{0xa4}, maxFrame+1)
	var sent, received []Event
	var sendBudget, receiveBudget int
	peer := wire{conn: send, threshold: 0, events: &sent, budget: &sendBudget}
	done := make(chan error, 1)
	go func() { done <- peer.send(8, body) }()
	reader := wire{conn: receive, threshold: 0, events: &received, budget: &receiveBudget}
	got, err := reader.read()
	if err != nil || got.id != 8 || !bytes.Equal(got.data, body) {
		t.Fatalf("read compressed packet 0x%x with %d bytes: %v", got.id, len(got.data), err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
