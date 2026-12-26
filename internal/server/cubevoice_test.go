package server

import "testing"

func TestCubeVoiceBySize(t *testing.T) {
	for _, tc := range []struct {
		name         string
		source       int32
		small, large [2]int32
	}{
		{"slime", 5, [2]int32{1547, 1546}, [2]int32{1495, 1494}},
		{"magma_cube", 5, [2]int32{964, 949}, [2]int32{963, 962}},
		{"sulfur_cube", 6, [2]int32{1964, 1963}, [2]int32{1935, 1933}},
	} {
		for _, size := range []int32{0, 1, 2, 3, 4, 6, 16, 127} {
			e := &Entity{Type: mustEntityType(tc.name), CubeSize: size}
			want := tc.large
			if size <= 1 {
				want = tc.small
			}
			v := mobVoiceOf(e)
			if [2]int32{v.hurt, v.death} != want || v.src() != tc.source || v.secondDeath != 0 || v.vol != .4*float32(max(1, size)) {
				t.Fatalf("%s size %d: %+v", tc.name, size, v)
			}
		}
	}
}
