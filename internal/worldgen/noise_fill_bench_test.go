package worldgen

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"reflect"
	"runtime"
	"sync"
	"testing"
)

// Chunk coordinates used by the four-player normal cold join profile.
var noiseFillProbeChunks = [4][2]int32{{256, -256}, {256, 256}, {-256, 256}, {-256, -256}}

func newNoiseFillProbeState(tb testing.TB) *RandomState {
	tb.Helper()
	rs, err := NewRandomState(Vanilla(), "overworld", 12345)
	if err != nil {
		tb.Fatal(err)
	}
	return rs
}

func TestNoiseFillConcurrentGolden(t *testing.T) {
	rs := newNoiseFillProbeState(t)
	var columns [len(noiseFillProbeChunks)]*NoiseColumn
	var concurrent [len(noiseFillProbeChunks)]*NoiseColumn
	var workers sync.WaitGroup
	for i, p := range noiseFillProbeChunks {
		workers.Go(func() { concurrent[i] = rs.FillNoise(p[0], p[1]) })
	}
	for i, p := range noiseFillProbeChunks {
		columns[i] = rs.FillNoise(p[0], p[1])
	}
	workers.Wait()
	for i, column := range columns {
		if !reflect.DeepEqual(concurrent[i], column) {
			t.Fatalf("serial and concurrent columns differ for %v", noiseFillProbeChunks[i])
		}
	}
	// Include all cells, column metadata and the ordered fluid marks.
	encoded, err := json.Marshal(columns)
	if err != nil {
		t.Fatal(err)
	}
	const want = "f76531e0369bc007316672a3f76e3052b8b291f28c11951f1557a079d1f2216f"
	if got := fmt.Sprintf("%x", sha256.Sum256(encoded)); got != want {
		t.Fatalf("noise fill digest %s, want %s", got, want)
	}
}

func BenchmarkNoiseFillColdColumns(b *testing.B) {
	rs := newNoiseFillProbeState(b)
	b.Run("Serial", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			for _, p := range noiseFillProbeChunks {
				runtime.KeepAlive(rs.FillNoise(p[0], p[1]))
			}
		}
	})
	b.Run("Parallel", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		b.RunParallel(func(pb *testing.PB) {
			for pb.Next() {
				for _, p := range noiseFillProbeChunks {
					runtime.KeepAlive(rs.FillNoise(p[0], p[1]))
				}
			}
		})
	})
}
