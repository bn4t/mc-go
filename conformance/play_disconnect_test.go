package conformance

import (
	"bytes"
	"errors"
	"io"
	"net"
	"testing"
	"time"
)

// The sender never reads. Any acknowledgement would stall the reader
// before it could report the disconnect or the missing final packet.
func TestWaitDisconnectWithPendingControl(t *testing.T) {
	for _, terminal := range []bool{false, true} {
		t.Run(map[bool]string{false: "early close", true: "reason then close"}[terminal], func(t *testing.T) {
			receive, send := net.Pipe()
			defer receive.Close()
			var sent, received []Event
			var sendBudget, receiveBudget int
			peer := wire{conn: send, threshold: -1, events: &sent, budget: &sendBudget}
			client := &PlayClient{wire: &wire{conn: receive, threshold: -1, events: &received, budget: &receiveBudget}, config: Config{Timeout: 3 * time.Second}}
			done := make(chan error, 1)
			reason := []byte{8, 0, 3, 'b', 'y', 'e'}
			go func() {
				defer send.Close()
				for _, p := range []Packet{{0x0b, []byte{2}}, {0x2c, make([]byte, 8)}, {0x48, []byte{3}}} {
					if err := peer.send(p.ID, p.Data); err != nil {
						done <- err
						return
					}
				}
				if terminal {
					done <- peer.send(0x20, reason)
				} else {
					done <- nil
				}
			}()
			p, err := client.WaitDisconnect(t.Context())
			if terminal {
				if err != nil || p.ID != 0x20 || !bytes.Equal(p.Data, reason) {
					t.Fatalf("disconnect %#v, %v", p, err)
				}
				_, err = client.ReadPacket(t.Context())
			}
			if !errors.Is(err, io.EOF) {
				t.Fatalf("expected EOF, got %v", err)
			}
			if err := <-done; err != nil {
				t.Fatal(err)
			}
		})
	}
}
