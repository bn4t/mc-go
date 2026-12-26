//go:build blackbox

package blackbox

import (
	"bytes"
	"context"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

// Give level.dat and server.properties conflicting settings. Check the
// dedicated process, not just an embedded world loader or an NBT reader.
func TestDedicatedDifficultyStartupParity(t *testing.T) {
	jar := blackboxJar(t)
	cases := []struct {
		name, saved  string
		locked, hard bool
		prop         string
		configHard   bool
		want         byte
		wantName     string
		wantHard     bool
	}{
		{"saved", "peaceful", false, false, "normal", false, 2, "Normal", false},
		{"locked", "hard", true, false, "easy", false, 1, "Easy", false},
		{"hardcore", "hard", true, true, "peaceful", false, 3, "Hard", true},
		{"enable", "normal", false, false, "easy", true, 1, "Easy", false},
		{"change", "easy", true, false, "normal", true, 2, "Normal", false},
		{"fresh", "", false, false, "peaceful", true, 3, "Hard", true},
	}
	for _, target := range []string{"vanilla", "mc-go"} {
		for _, tc := range cases {
			t.Run(target+"/"+tc.name, func(t *testing.T) {
				port, rconPort := rconIPv4FixturePorts(t)
				dir := t.TempDir()
				root := filepath.Join(dir, "world")
				if tc.saved != "" {
					if err := world.WriteLevel(world.LevelData{
						Dir: root, LevelName: "world", Generator: "flat", Seed: 72, Spawn: [3]int{8, -60, 8},
						Difficulty: tc.saved, DifficultyLocked: tc.locked, Hardcore: tc.hard,
					}); err != nil {
						t.Fatal(err)
					}
					checkStartupSettings(t, root, tc.saved, tc.locked, tc.hard)
				}
				props := dedicatedConsoleProperties(rconPort, false)
				props["difficulty"] = tc.prop
				props["hardcore"] = strconv.FormatBool(tc.configHard)
				writeVanillaServerDir(t, dir, port, props, nil)
				var wait func() int
				if target == "vanilla" {
					_, _, wait = vanillaConsoleExisting(t, jar, port, dir)
				} else {
					wait = startDedicatedConsole(t, dir, port).wait
				}
				control := dedicatedConsoleRCON(t, rconPort)
				ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
				defer cancel()
				c := compactSaveOpen(t, ctx, fmt.Sprintf("127.0.0.1:%d", port), 776, "ModeReader")
				var joins, updates int
				want := []byte{tc.want, 0}
				if tc.locked {
					want[1] = 1
				}
				for _, p := range c.InitialPackets() {
					switch p.ID {
					case server.IDPlayJoinGame:
						joins++
						r := protocol.NewPacketReader(p.Data)
						_, e := r.Int()
						hc, err := r.Bool()
						if e != nil || err != nil || hc != tc.wantHard {
							t.Errorf("hardcore %t, errors %v %v, want %t", hc, e, err, tc.wantHard)
						}
					case server.IDPlayDifficulty:
						updates++
						if !bytes.Equal(p.Data, want) {
							t.Errorf("difficulty %x, want %x", p.Data, want)
						}
					}
				}
				if joins != 1 || updates != 1 {
					t.Errorf("join packets %d, difficulty packets %d", joins, updates)
				}
				_ = c.Close()
				checkRCONIPv4Reply(t, control, 78, "difficulty", "The difficulty is "+tc.wantName)
				checkRCONIPv4ReplyWithin(t, control, 80, "stop", "Stopping the server", 45*time.Second)
				if code := wait(); code != 0 {
					t.Fatalf("exit %d", code)
				}
				checkStartupSettings(t, root, strings.ToLower(tc.wantName), tc.locked, tc.wantHard)
			})
		}
	}
}

func checkStartupSettings(t *testing.T, root, mode string, lock, hard bool) {
	t.Helper()
	data := readWorldDifficultySettings(t, root)
	var l, h int8
	if lock {
		l = 1
	}
	if hard {
		h = 1
	}
	if data["difficulty"] != mode || data["locked"] != l || data["hardcore"] != h {
		t.Errorf("saved %v, want %s lock %d hardcore %d", data, mode, l, h)
	}
}
