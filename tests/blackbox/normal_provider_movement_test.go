package blackbox

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/server"
)

func TestNormalProviderWarmMovement(t *testing.T) {
	const actor = "HaloWalker"
	center := [2]int32{256, -256}
	pos := [3]float64{float64(center[0]*16) + 15.5, 300, float64(center[1]*16) + 8.5}
	data := fmt.Sprintf(`{"version":3,"players":{"%s":{"dim":"minecraft:overworld","x":%g,"y":%g,"z":%g,"position_saved":true,"health":20,"food":20,"saturation":5}}}`, actor, pos[0], pos[1], pos[2])
	path := filepath.Join(t.TempDir(), "players.json")
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	var running *server.Server
	addr := requireMcGoOnlyCfg(t, func(s *server.Server) {
		running = s
		s.LevelType, s.WorldSeed, s.GenerateStructures = server.LevelTypeNormal, 12345, false
		s.GameMode, s.StartFrozen = server.GameModeAdventure, true
		s.ViewDistance, s.SimulationDistance, s.DataPath = 2, 2, path
		s.SetOpLevel(actor, 4)
		if err := s.LoadServerData(); err != nil {
			t.Fatal(err)
		}
	})
	if running.World().PeekBaseChunk(int(center[0]), int(center[1])) != nil {
		t.Fatal("movement control did not start with a cold destination")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Minute)
	defer cancel()
	c, err := conformance.OpenPlay(ctx, conformance.Config{Endpoint: addr, Protocol: 776, Username: actor, Timeout: 3 * time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	shape := liveWindowShape(t, 776)
	initial := c.InitialPackets()
	if err := checkColdJoinPosition(initial, pos); err != nil {
		t.Fatal(err)
	}
	w := &liveWindowTrace{}
	if err := readLiveWindow(ctx, c, shape, w, center, initial, nil); err != nil {
		t.Fatal(err)
	}
	liveWindowFence(t, ctx, c, shape, w, "halo-initial")
	first := maps.Clone(w.loaded)
	if len(first) != 49 {
		t.Fatalf("initial window has %d columns, want 49", len(first))
	}
	for _, step := range []struct {
		label  string
		dx     int32
		digest string
	}{
		{"east", 1, "a7ef6967c1c46915e007e3b9a59a2bbda5b094a3eab3a7707dba21cad515fa52"},
		{"return", 0, "bd92012903962f53c2f131173a1920ced6b38f4cbfefec117515b486c84d6431"},
	} {
		want := [2]int32{center[0] + step.dx, center[1]}
		beforeChunks, beforeForgets := w.chunks, w.forgets
		if err := c.Move(pos[0]+float64(step.dx), pos[1], pos[2], 0, 0, false); err != nil {
			t.Fatal(err)
		}
		if err := readLiveWindow(ctx, c, shape, w, want, nil, nil); err != nil {
			t.Fatalf("%s: %v", step.label, err)
		}
		liveWindowFence(t, ctx, c, shape, w, "halo-"+step.label)
		if w.chunks-beforeChunks != 7 || w.forgets-beforeForgets != 7 || len(w.loaded) != 49 {
			t.Fatalf("%s streamed %d, forgot %d, retained %d columns", step.label, w.chunks-beforeChunks, w.forgets-beforeForgets, len(w.loaded))
		}
		digest := sha256.New()
		for dx := int32(-3); dx <= 3; dx++ {
			for dz := int32(-3); dz <= 3; dz++ {
				key := [2]int32{want[0] + dx, want[1] + dz}
				body := w.loaded[key]
				if original, ok := first[key]; ok && !bytes.Equal(body, original) {
					t.Fatalf("%s column %v differs from initial chunk and light body", step.label, key)
				}
				digest.Write(binary.BigEndian.AppendUint32(nil, uint32(len(body))))
				digest.Write(body)
			}
		}
		wireDigest := fmt.Sprintf("%x", digest.Sum(nil))
		if wireDigest != step.digest {
			t.Fatalf("%s window digest %s, want %s", step.label, wireDigest, step.digest)
		}
		t.Logf("warm movement %s center=%v window=%d streamed=7 forgot=7 wire_sha256=%s", step.label, want, len(w.loaded), wireDigest)
	}
}
