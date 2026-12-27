package server

import (
	"runtime"
	"sync"
	"testing"
	"time"
)

func TestChunkEncoderSettings(t *testing.T) {
	for _, c := range []struct {
		cpus, configured, jobs int
		bytes                  int64
		want, maxJobs          int
		maxBytes               int64
	}{
		{1, 0, 0, 0, 1, 128, 64 << 20},
		{8, 0, 0, 0, 8, 128, 64 << 20},
		{48, 0, 0, 0, 48, 128, 64 << 20},
		{2048, 0, 0, 0, 128, 128, 64 << 20},
		{2048, 0, 4096, 4 << 30, 2048, 4096, 4 << 30},
		{64, 8, 4, 1 << 20, 4, 4, 1 << 20},
		{2, 8, 16, 4 << 20, 2, 16, 4 << 20},
		{16, 2, 8, 2 << 20, 2, 8, 2 << 20},
	} {
		s := &Server{ChunkEncodingWorkers: c.configured, ChunkEncodingJobs: c.jobs, ChunkEncodingBytes: c.bytes}
		w, j, b := s.chunkEncodingSettings(c.cpus)
		if w != c.want || j != c.maxJobs || b != c.maxBytes {
			t.Fatalf("%+v got %d workers %d jobs %d bytes", c, w, j, b)
		}
	}
}

// Exercise real pool startup under an eight-lane scheduler even on
// smaller hosts. Blocking jobs measure admission, not CPU throughput.
func TestChunkEncoderAutomaticLanes(t *testing.T) {
	prev := runtime.GOMAXPROCS(8)
	defer runtime.GOMAXPROCS(prev)
	s := &Server{ChunkEncodingJobs: 8, ChunkEncodingBytes: 8}
	pool := s.chunkEncodingPool()
	defer s.stopChunkEncoder()
	r, ok := pool.tryReserve(8, 8)
	if !ok {
		t.Fatal("reservation")
	}
	defer r.Close()
	started := make(chan int, 8)
	gate := make(chan struct{})
	release := sync.OnceFunc(func() { close(gate) })
	defer release()
	var futures [8]*chunkFuture
	for i := range futures {
		futures[i] = r.Submit(1, func() ([]byte, error) {
			started <- i
			<-gate
			return []byte{byte(i)}, nil
		})
	}
	timeout := time.NewTimer(5 * time.Second)
	defer timeout.Stop()
	var seen [8]bool
	for n := range futures {
		select {
		case id := <-started:
			if seen[id] {
				t.Fatal("duplicate", id)
			}
			seen[id] = true
		case <-timeout.C:
			t.Fatalf("only %d of 8 lanes started", n)
		}
	}
	if _, ok := pool.tryReserve(1, 1); ok {
		t.Fatal("exceeded the in-flight limit")
	}
	release()
	for i, f := range futures {
		b, err := f.wait(nil)
		if err != nil || len(b) != 1 || b[0] != byte(i) {
			t.Fatal(i, b, err)
		}
	}
}
