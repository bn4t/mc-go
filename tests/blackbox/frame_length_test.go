package blackbox

import (
	"errors"
	"io"
	"net"
	"syscall"
	"testing"
	"time"
)

func TestFrameLengthPrefixParity(t *testing.T) {
	tg := requireBlackbox(t)
	defer tg.cleanup()

	for _, target := range []struct {
		name, address string
	}{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			for _, tc := range []struct {
				name     string
				prefix   []byte
				wantWait bool
			}{
				{"zero", []byte{0}, false},
				{"maximum", []byte{0xff, 0xff, 0x7f}, true},
				{"three_continuations", []byte{0x80, 0x80, 0x80}, false},
			} {
				t.Run(tc.name, func(t *testing.T) {
					conn, err := net.DialTimeout("tcp", target.address, time.Second)
					if err != nil {
						t.Fatal(err)
					}
					defer conn.Close()
					if _, err := conn.Write(tc.prefix); err != nil {
						t.Fatal(err)
					}
					if err := conn.SetReadDeadline(time.Now().Add(750 * time.Millisecond)); err != nil {
						t.Fatal(err)
					}
					_, err = io.ReadFull(conn, make([]byte, 1))
					if tc.wantWait {
						var networkError net.Error
						if !errors.As(err, &networkError) || !networkError.Timeout() {
							t.Fatalf("read after incomplete legal frame = %v, want timeout", err)
						}
					} else if !errors.Is(err, io.EOF) && !errors.Is(err, syscall.ECONNRESET) {
						t.Fatalf("read after invalid prefix = %v, want connection close", err)
					}
				})
			}
		})
	}
}
