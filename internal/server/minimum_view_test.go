package server

import "testing"

func TestEffectiveViewRadius(t *testing.T) {
	var q Session
	for distance := -2; distance <= 64; distance++ {
		for announced := 0; announced <= 255; announced++ {
			q.info.ViewDistance = byte(announced)
			want := max(announced, minViewDistance)
			if distance > 0 {
				want = min(want, distance)
			}
			if got := q.viewRadius(distance); got != want {
				t.Fatalf("server=%d client=%d got %d want %d", distance, announced, got, want)
			}
		}
	}
}

func BenchmarkFixedViewDistance(b *testing.B) {
	var q Session
	q.info.ViewDistance = 8
	for _, dist := range []int{2, 8} {
		name := "minimum"
		if dist == 8 {
			name = "negotiated"
		}
		b.Run(name, func(b *testing.B) {
			for b.Loop() {
				if q.viewRadius(dist) != dist {
					b.Fatal(dist)
				}
			}
		})
	}
}
