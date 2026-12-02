package compression

import (
	"bytes"
	"compress/zlib"
	"testing"
)

func TestDeflateRetainedStreamsMatchFreshWriter(t *testing.T) {
	for _, marker := range []string{"first", "second", "third", "fourth"} {
		t.Run(marker, func(t *testing.T) {
			t.Parallel()
			inputs := [][][]byte{
				{bytes.Repeat([]byte(marker), 8000)},
				{[]byte{0xac, 0x02}, bytes.Repeat([]byte(marker+" again"), 2000)},
				{nil},
			}
			retained := make([][]byte, len(inputs))
			for i, parts := range inputs {
				var err error
				retained[i], err = Deflate(parts...)
				if err != nil {
					t.Fatalf("stream %d: %v", i, err)
				}
			}

			for i, parts := range inputs {
				var want bytes.Buffer
				fresh := zlib.NewWriter(&want)
				for _, part := range parts {
					if _, err := fresh.Write(part); err != nil {
						t.Fatal(err)
					}
				}
				if err := fresh.Close(); err != nil {
					t.Fatal(err)
				}
				if !bytes.Equal(retained[i], want.Bytes()) {
					t.Errorf("stream %d changed after reuse", i)
				}
			}
		})
	}
}
