package server

import (
	"crypto/sha256"
	"fmt"
	"reflect"
	"testing"

	"mc-go/internal/worldgen"
)

// SHA-256 of the complete 128x128 color arrays saved by the official
// server for nine cartographers in a seed-12345 normal overworld.
func TestExplorerMapPixels(t *testing.T) {
	g, err := worldgen.NewGenerator(worldgen.Vanilla(), "overworld", "overworld", 12345)
	if err != nil {
		t.Fatal(err)
	}
	g.RS.SetLevelBounds(-64, 384)
	g.Structures = true
	for id, tt := range []struct {
		x, z, cx, cz int32
		digest       string
	}{
		{-1056, -1568, -832, -1344, "e1294132125193141aa8aae96bb832395114093434de39a9dc737673de44e872"},
		{1760, -1360, 1728, -1344, "b7d2c3b16e2c09153e553703c8bdc208432bc679c4f0381fe8aacc3dfe7dd0bb"},
		{0, 224, 192, 192, "9508b6b152849e90a8d27e605d965dc01ec85dbea4ea4d70f22a5f459f15590e"},
		{4656, 7056, 4800, 6848, "b155c593ec0bb245f101d4d8c253a010910637fb766e7d088ee46edd21933533"},
		{1456, 1200, 1216, 1216, "02a75f80e34f94e238be2256dc4ba31b6ff42e2ccaf0dcd2d5f715217f64f08a"},
		{1200, -368, 1216, -320, "2e8edaae983497740f3821e8f72240114c8f767a1959b709bed3316650955aff"},
		{-2336, 592, -2368, 704, "faee565e9731c728ea75fabf90aa4bf89785dbd706942f86fcba38cb642bf562"},
		{-1520, 32, -1344, 192, "284a2b69779878281332b3145212c2b4ec60dc895f3a2a2b750dd782842f8d1e"},
		{160, 880, 192, 704, "ef312ec013478211c90644988dff6c9e3f2ce76ff388b8545b432aa25e79c1fc"},
		{-2016, -1696, -1856, -1856, "d4814c5bd7bdee443b7ac7babcb0051d9a456b4bb78cea13c984fe5132a6a031"},
		{-2560, 16, -2368, 192, "f2d01496611aa44a46d0981f75550230c1c052bf8c87685d4aa869eff6030ac2"},
		{608, -1840, 704, -1856, "9543a8092288acffa218eecefd867aae1c142d8d67e60630e685d672e8516b3a"},
		{-480, -304, -320, -320, "b3a05c2c66a916a240768637efde3da1e6da1d014b2f1643d316fd0665752e8d"},
		{4224, 8272, 4288, 8384, "4fe7b59af6de3b665b67788cc2f99892ab827efae3a467342b3bb4e3bc8e5bfe"},
	} {
		md := explorerMapData(g, "minecraft:overworld", worldgen.BlockPos{tt.x, 0, tt.z}, 2)
		payload := md.nativePayload()
		colors, ok := payload["colors"].([]byte)
		if !ok || len(colors) != 128*128 {
			t.Fatalf("map %d: expected 16384 color bytes, got %d", id, len(colors))
		}
		if got := fmt.Sprintf("%x", sha256.Sum256(colors)); got != tt.digest {
			t.Errorf("map %d: colors SHA-256 %s, want %s", id, got, tt.digest)
		}
		want := map[string]any{"dimension": "minecraft:overworld", "xCenter": tt.cx, "zCenter": tt.cz, "scale": int8(2), "unlimitedTracking": int8(1), "colors": colors}
		if !reflect.DeepEqual(payload, want) {
			t.Errorf("map %d: wrong native fields for center (%d,%d)", id, tt.cx, tt.cz)
		}
		if loaded, ok := decodeNativeMap(payload); !ok || !reflect.DeepEqual(md, loaded) {
			t.Errorf("map %d: native round trip changed data", id)
		}
	}
}
