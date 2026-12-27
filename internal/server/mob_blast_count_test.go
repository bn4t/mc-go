package server

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"

	"mc-go/internal/protocol"
	"mc-go/internal/world"
)

func TestBlockBlastResistanceFacts(t *testing.T) {
	data, err := os.ReadFile("testdata/vanilla-26.2/block_explosion_resistance.tsv")
	if err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprintf("%x", sha256.Sum256(data)); got != "1f3358830cd9379920ca4a4f0586609c744ae64439ff44c22726c8720883929a" {
		t.Fatal("unexpected measured block resistance input", got)
	}
	rows := bytes.Split(bytes.TrimSpace(data), []byte{'\n'})
	if len(rows) != 1196 || len(blastResistance) != len(rows) || len(world.BlockNames()) != len(rows) {
		t.Fatal("block counts", len(rows), len(blastResistance), len(world.BlockNames()))
	}
	for i, row := range rows {
		cols := strings.Split(string(row), "\t")
		if len(cols) != 3 || cols[0] != strconv.Itoa(i) {
			t.Fatal("bad block record", string(row))
		}
		name := strings.TrimPrefix(cols[1], "minecraft:")
		want, err := strconv.ParseFloat(cols[2], 32)
		got, present := blastResistance[name]
		if _, ok := world.BlockStateOf(name, nil); !ok || !present || err != nil || float32(want) != got {
			t.Fatalf("record %s lookup %v present %t", row, got, present)
		}
	}
}

func TestMobBlastSampleAndKeep(t *testing.T) {
	s := simulationTestServer(t)
	d := s.dims[dimOverworld]
	center := world.Pos{X: -2, Y: 140, Z: 3}
	east := center
	east.X++
	glass := mkBlockState(t, "glass", nil)
	for _, l := range []struct {
		wall string
		want int
	}{
		{"air", 27}, {"obsidian", 26},
	} {
		d.w.SetBlock(east, mkBlockState(t, l.wall, nil))
		cells := s.explodeBlockPositionsRes(dimOverworld, -1.5, 140.5, 3.5, 1, explosionResistFor)
		seen := map[world.Pos]bool{}
		for _, p := range cells {
			if seen[p] || p.X < -3 || p.X > -1 || p.Y < 139 || p.Y > 141 || p.Z < 2 || p.Z > 4 {
				t.Fatal(l, "unexpected sample", p)
			}
			seen[p] = true
		}
		if len(seen) != l.want || !seen[center] || seen[east] != (l.wall == "air") {
			t.Fatal(l, seen)
		}
	}
	for _, kind := range []string{"creeper", "fireball", "wither_skull"} {
		src := &Entity{Type: mustEntityType(kind), Dim: dimOverworld, ID: 23}
		var b protocol.Buffer
		entityExplosion(src).writeBlockParticles(&b)
		if got := fmt.Sprintf("%x", b.Bytes()); got != "02423f0000003f80000001453f8000003f80000001" {
			t.Fatal(kind, got)
		}
		d.w.SetBlock(center, glass)
		s.explodePower(src, -1.5, 140.5, 3.5, 1, false)
		if d.w.GetBlock(center) != glass {
			t.Fatal(kind, "protected center lost")
		}
		s.explodePower(src, -1.5, 140.5, 3.5, 1, true)
		if d.w.GetBlock(center) != world.Air {
			t.Fatal(kind, "unprotected center retained")
		}
	}
}
