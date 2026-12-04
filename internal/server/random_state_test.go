package server

import (
	"slices"
	"sync"
	"sync/atomic"
	"testing"
)

func TestRandomStateSequence(t *testing.T) {
	r := newRandState(0xfffffffffffffff8)
	want := [...]uint64{
		0x88fca0195de67e12,
		0x9d6c5153eac04398,
		0x22546c5b67d189ad,
		0x7cb42c27591e99f5,
		0x6b7920bb89e82f98,
		0xc8022e2bbf653c22,
	}
	for i, expected := range want {
		if got := r.next(); got != expected {
			t.Fatalf("draw %d = %#016x, want %#016x", i, got, expected)
		}
	}
}

func TestRandomStateConcurrentDraws(t *testing.T) {
	const seed = 0x5deece66d
	const workers, draws = 16, 512
	shared := newRandState(seed)
	got := make([]uint64, workers*draws)
	start := make(chan struct{})
	var group sync.WaitGroup
	for worker := range workers {
		group.Go(func() {
			<-start
			for i := range draws {
				got[worker*draws+i] = shared.next()
			}
		})
	}
	close(start)
	group.Wait()

	serial := newRandState(seed)
	want := make([]uint64, len(got))
	for i := range want {
		want[i] = serial.next()
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatal("concurrent draws did not reserve every value from the serial stream once")
	}
	if got, want := shared.next(), serial.next(); got != want {
		t.Fatalf("next draw after shared draws = %#016x, want %#016x", got, want)
	}
}

var benchmarkRandomStateResult uint64

func BenchmarkRandomState(b *testing.B) {
	b.Run("serial", func(b *testing.B) {
		r := newRandState(0x5deece66d)
		var checksum uint64
		b.ReportAllocs()
		for b.Loop() {
			checksum ^= r.next()
		}
		benchmarkRandomStateResult = checksum
	})
	b.Run("shared", func(b *testing.B) {
		r := newRandState(0x5deece66d)
		var checksums atomic.Uint64
		b.ReportAllocs()
		b.RunParallel(func(pb *testing.PB) {
			var checksum uint64
			for pb.Next() {
				checksum ^= r.next()
			}
			checksums.Add(checksum)
		})
		benchmarkRandomStateResult = checksums.Load()
	})
}
