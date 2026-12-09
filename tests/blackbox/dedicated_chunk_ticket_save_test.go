//go:build blackbox

package blackbox

import (
	"bytes"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"mc-go/internal/nbt"
	"mc-go/internal/world"
)

func TestDedicatedForcedChunkTicketSaveParity(t *testing.T) {
	const over = "minecraft:overworld"
	const nether = "minecraft:the_nether"
	const end = "minecraft:the_end"
	const save = "Saving the game (this may take a moment!)Saved the game"
	const empty = "No force loaded chunks were found in minecraft:overworld"
	jar := blackboxJar(t)
	check := func(t *testing.T, control net.Conn, request int32, cmd, want string) {
		t.Helper()
		checkRCONIPv4ReplyWithin(t, control, request, cmd, want, 45*time.Second)
	}
	checkOtherDimensions := func(t *testing.T, control net.Conn) {
		t.Helper()
		check(t, control, 81, "execute in "+nether+" run forceload query", "A force loaded chunk was found in minecraft:the_nether at: [-2, 2]")
		check(t, control, 82, "execute in "+end+" run forceload query", "A force loaded chunk was found in minecraft:the_end at: [2, -3]")
	}
	assertOtherDimensions := func(t *testing.T, dir string) {
		t.Helper()
		assertForcedTicketFile(t, dir, nether, [2]int32{-2, 2})
		assertForcedTicketFile(t, dir, end, [2]int32{2, -3})
	}
	for _, pair := range [][2]string{{"vanilla", "mc-go"}, {"mc-go", "vanilla"}} {
		writer, reader := pair[0], pair[1]
		t.Run(writer+"-to-"+reader, func(t *testing.T) {
			source := t.TempDir()
			control, stop := startDedicatedWorldRCON(t, jar, source, writer, nil, nil)
			check(t, control, 90, "forceload add 8 8", "Marked chunk [0, 0] in minecraft:overworld to be force loaded")
			check(t, control, 91, "forceload add -17 42", "Marked chunk [-2, 2] in minecraft:overworld to be force loaded")
			check(t, control, 92, "execute in "+nether+" run forceload add -17 42", "Marked chunk [-2, 2] in minecraft:the_nether to be force loaded")
			check(t, control, 93, "execute in "+end+" run forceload add 33 -33", "Marked chunk [2, -3] in minecraft:the_end to be force loaded")
			check(t, control, 94, "save-all flush", save)
			stop()
			sourceWorld := filepath.Join(source, "world")
			assertForcedTicketFile(t, sourceWorld, over, [2]int32{0, 0}, [2]int32{-2, 2})
			assertOtherDimensions(t, sourceWorld)

			cold := t.TempDir()
			coldWorld := filepath.Join(cold, "world")
			copyVerifiedNormalColdWorld(t, sourceWorld, coldWorld, writer+" forced tickets to "+reader)
			control, stop = startDedicatedWorldRCON(t, jar, cold, reader, nil, nil)
			check(t, control, 90, "forceload query", "2 force loaded chunks were found in minecraft:overworld at: [0, 0], [-2, 2]")
			checkOtherDimensions(t, control)
			check(t, control, 91, "forceload remove 8 8", "Unmarked chunk [0, 0] in minecraft:overworld for force loading")
			check(t, control, 92, "forceload remove -17 42", "Unmarked chunk [-2, 2] in minecraft:overworld for force loading")
			check(t, control, 93, "forceload query", empty)
			check(t, control, 94, "save-all flush", save)
			stop()
			assertForcedTicketFile(t, coldWorld, over)
			assertOtherDimensions(t, coldWorld)

			if writer == "vanilla" {
				for _, target := range []string{"vanilla", "mc-go"} {
					t.Run("damaged-overworld-"+target, func(t *testing.T) {
						dir := t.TempDir()
						saved := filepath.Join(dir, "world")
						copyVerifiedNormalColdWorld(t, sourceWorld, saved, "forced ticket recovery")
						if err := os.Truncate(dedicatedTicketFile(saved, over), 12); err != nil {
							t.Fatal(err)
						}
						control, stop := startDedicatedWorldRCON(t, jar, dir, target, nil, nil)
						check(t, control, 90, "forceload query", empty)
						checkOtherDimensions(t, control)
						check(t, control, 91, "forceload add 8 8", "Marked chunk [0, 0] in minecraft:overworld to be force loaded")
						check(t, control, 92, "save-all flush", save)
						stop()
						assertForcedTicketFile(t, saved, over, [2]int32{0, 0})
						assertOtherDimensions(t, saved)
					})
				}
			}
		})
	}
}

func dedicatedTicketFile(dir, dimension string) string {
	return filepath.Join(world.DimensionDir(dir, dimension), "data", "minecraft", "chunk_tickets.dat")
}

func assertForcedTicketFile(t *testing.T, dir, dimension string, chunks ...[2]int32) {
	t.Helper()
	path := dedicatedTicketFile(dir, dimension)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	got, err := readGzipNBTBlackbox(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("decode %s: %v", path, err)
	}
	payload := map[string]any{}
	if len(chunks) != 0 {
		tickets := nbt.List{Elem: nbt.TagCompound}
		for _, pos := range chunks {
			tickets.Items = append(tickets.Items, map[string]any{
				"type": "minecraft:forced", "level": int32(31), "chunk_pos": []int32{pos[0], pos[1]},
			})
		}
		payload["tickets"] = tickets
	}
	want := map[string]any{"DataVersion": int32(world.DataVersion26_2), "data": payload}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%s = %#v, want %#v", path, got, want)
	}
}
