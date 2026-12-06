//go:build blackbox

package blackbox

import (
	"slices"
	"testing"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestChunkBiomeUpdateWireParity(t *testing.T) {
	const op = "BiomeWire"
	const packetID = 0x0d
	targets := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor(op)}, nil)
	defer targets.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			peer := openChatTestPeer(t, target.addr, op)
			ids := peer.RegistryEntries("minecraft:worldgen/biome")
			void, desert, plains := int32(slices.Index(ids, "minecraft:the_void")), int32(slices.Index(ids, "minecraft:desert")), int32(slices.Index(ids, "minecraft:plains"))
			if min(void, desert, plains) < 0 {
				t.Fatal("biomes needed by the fixture are missing from Configuration")
			}
			const first = 25 // quart x=1, y=1, z=2 in the ground section
			const west = 27  // quart x=3, y=1, z=2 in column -1
			const east = 24  // quart x=0, y=1, z=2 in column 0
			steps := []struct {
				command string
				want    map[int32]map[int]int32
			}{
				{"fillbiome 4 -60 8 4 -60 8 minecraft:desert", map[int32]map[int]int32{0: {first: desert}}},
				{"fillbiome 4 -60 8 4 -60 8 minecraft:plains replace minecraft:the_void", map[int32]map[int]int32{0: {first: desert}}},
				{"fillbiome -1 -60 8 0 -60 8 minecraft:plains", map[int32]map[int]int32{-1: {west: plains}, 0: {east: plains, first: desert}}},
			}
			assertBiomes := func(column int32, cells []int32, edits map[int]int32) {
				t.Helper()
				for i, got := range cells {
					want := void
					if v, ok := edits[i]; ok {
						want = v
					}
					if got != want {
						t.Fatalf("column %d biome cell %d = %d, want %d", column, i, got, want)
					}
				}
			}
			for _, step := range steps {
				packets := capturePlayCommand(t, peer, step.command, packetID)
				seen := make(map[int32]bool)
				var updates int
				for _, p := range packets {
					if p.ID != packetID {
						continue
					}
					updates++
					r := protocol.NewPacketReader(p.Data)
					n, err := r.VarInt()
					if err != nil || int(n) != len(step.want) {
						t.Fatalf("column count %d, error %v, want %d", n, err, len(step.want))
					}
					for range n {
						pos, errPos := r.Long()
						payload, errPayload := r.ByteArray()
						x, z := int32(pos), int32(pos>>32)
						edits, expected := step.want[x]
						if errPos != nil || errPayload != nil || z != 0 || !expected || seen[x] {
							t.Fatalf("unexpected or duplicate column %d,%d (position %v, payload %v)", x, z, errPos, errPayload)
						}
						seen[x] = true
						data := protocol.NewPacketReader(payload)
						var cells []int32
						for range server.Sections {
							section, err := readPaletted(data, 64)
							if err != nil {
								t.Fatalf("column %d biome palette: %v", x, err)
							}
							cells = append(cells, section...)
						}
						if data.Remaining() != 0 {
							t.Fatalf("column %d has %d trailing biome bytes", x, data.Remaining())
						}
						assertBiomes(x, cells, edits)
					}
					if r.Remaining() != 0 {
						t.Fatalf("packet has %d trailing bytes", r.Remaining())
					}
				}
				if updates != 1 || len(seen) != len(step.want) {
					t.Fatalf("%q sent %d biome packets with columns %v", step.command, updates, seen)
				}
			}
			late := openChatTestPeer(t, target.addr, "BiomeLate")
			wantLate := steps[len(steps)-1].want
			seen := make(map[int32]bool)
			for _, p := range late.InitialPackets() {
				if p.ID != server.IDPlayChunkData {
					continue
				}
				chunk := parseWireChunk(t, target.name, p.Data, server.Sections)
				edits, expected := wantLate[chunk.x]
				if chunk.z != 0 || !expected {
					continue
				}
				var cells []int32
				for _, section := range chunk.biomes {
					cells = append(cells, section...)
				}
				seen[chunk.x] = true
				assertBiomes(chunk.x, cells, edits)
			}
			if len(seen) != len(wantLate) {
				t.Fatalf("late join saw edited columns %v", seen)
			}
		})
	}
}
