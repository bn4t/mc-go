package protocol

import (
	"bytes"
	"compress/zlib"
	"errors"
	"fmt"
	"io"
	"testing"
)

// Force use of the same decoder across successful reads, a failure
// during initialization, a partial stream and a bad trailer. Pool
// contents need not survive a collection.
func TestInflaterReset(t *testing.T) {
	var d packetInflater
	data := bytes.Repeat([]byte("body"), 4098)
	good, err := Deflate(data)
	if err != nil {
		t.Fatal(err)
	}
	corrupt := bytes.Clone(good)
	corrupt[len(corrupt)-1] ^= 1
	read := func(frame []byte, n int, ok bool) []byte {
		t.Helper()
		got, err := d.decode(frame, n)
		if d.src.Size() != 0 {
			t.Fatal("retained frame")
		}
		if ok {
			if err != nil || !bytes.Equal(got, data) {
				t.Fatal("bad recovery", err, len(got))
			}
		} else if err == nil || got != nil {
			t.Fatal("accepted invalid frame", len(got))
		}
		return got
	}
	read([]byte{0}, 3, false)
	saved := read(good, len(data), true)
	for _, frame := range [][]byte{nil, {3, 7}, good[:1], good[:len(good)/2], good[:len(good)-4], good[:len(good)-1], corrupt} {
		read(frame, len(data), false)
		again := read(good, len(data), true)
		again[4] ^= 1
		if !bytes.Equal(saved, data) {
			t.Fatal("mutated prior payload")
		}
	}
	for _, size := range []int{0, 1, 8192, len(data) - 1, len(data) + 1, MaxInflatedLen} {
		read(good, size, false)
		read(good, len(data), true)
	}
}

func TestInflateOutputLimit(t *testing.T) {
	for _, n := range []int{0, 1, 255, 256, 8191, 8192, 8193, 32767, 32768, 32769, 65535, 65536, 65537, MaxInflatedLen} {
		data := bytes.Repeat([]byte{byte(n)}, n)
		z, err := Deflate(data)
		if err != nil {
			t.Fatal(err)
		}
		for _, size := range []int32{int32(n - 1), int32(n + 1)} {
			if got, err := Inflate(z, size); !errors.Is(err, ErrInflateMismatch) || got != nil {
				t.Fatal(n, size, len(got), err)
			}
		}
		got, err := Inflate(z, int32(n))
		if err != nil || cap(got) != n || !bytes.Equal(data, got) {
			t.Fatal(n, len(got), err)
		}
	}
}

func TestInflateConcurrentRetention(t *testing.T) {
	for i := range 8 {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			t.Parallel()
			var saved [24][]byte
			for j := range saved {
				payload := bytes.Repeat([]byte{byte(i), byte(j)}, 512+5*j)
				frame, err := Deflate(payload)
				if err != nil {
					t.Fatal(err)
				}
				b, err := Inflate(frame, int32(len(payload)))
				if err != nil || !bytes.Equal(b, payload) {
					t.Fatal("decode", i, j, err)
				}
				saved[j] = b
				clear(frame)
			}
			for j, p := range saved {
				if !bytes.Equal(p, bytes.Repeat([]byte{byte(i), byte(j)}, 512+5*j)) {
					t.Fatal("aliased", i, j)
				}
			}
		})
	}
}

func BenchmarkInflatePacket(b *testing.B) {
	for _, n := range []int{340, 4096, 65536} {
		body := make([]byte, n)
		for i := range body {
			body[i] = byte((i*31 + i/17) % 251)
		}
		z, err := Deflate(body)
		if err != nil {
			b.Fatal(err)
		}
		for _, mode := range []string{"fresh", "reuse"} {
			b.Run(fmt.Sprintf("%s/%d", mode, n), func(b *testing.B) {
				b.SetBytes(int64(n))
				b.ReportAllocs()
				for b.Loop() {
					var got []byte
					var err error
					if mode == "fresh" {
						r, e := zlib.NewReader(bytes.NewReader(z))
						if e != nil {
							b.Fatal(e)
						}
						got, err = io.ReadAll(io.LimitReader(r, int64(n)+1))
						r.Close()
					} else {
						got, err = Inflate(z, int32(n))
					}
					if err != nil || !bytes.Equal(got, body) {
						b.Fatal(err)
					}
				}
			})
		}
	}
}
