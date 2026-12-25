//go:build blackbox

package blackbox

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

// Install the same blank native records on each endpoint. Keep the player
// clock live while the simulation is frozen so water and lava cannot spread.
func startHeldMaps(t *testing.T, dimension string, centerX int32, scales []int8, actors ...string) (targets, string) {
	t.Helper()
	root := filepath.Join(t.TempDir(), "world")
	files := map[string]string{"ops.json": opsJSONFor(actors...)}
	write := func(key string, record map[string]any) {
		t.Helper()
		var b bytes.Buffer
		gz := gzip.NewWriter(&b)
		if err := nbt.WriteNamed(gz, "", map[string]any{"DataVersion": int32(world.DataVersion26_2), "data": record}); err != nil {
			t.Fatal(err)
		}
		if err := gz.Close(); err != nil {
			t.Fatal(err)
		}
		path := nativeMapTestPath(root, key)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, b.Bytes(), 0600); err != nil {
			t.Fatal(err)
		}
		files[nativeMapTestPath("world", key)] = b.String()
	}
	write("last_id", map[string]any{"map": int32(11 + len(scales))})
	for i, scale := range scales {
		write(fmt.Sprint(12+i), map[string]any{"dimension": dimension, "xCenter": centerX, "zCenter": int32(0), "scale": scale, "unlimitedTracking": int8(1), "colors": make([]byte, 128*128)})
	}
	tg := requireBlackboxFiles(t, map[string]string{"view-distance": "2", "simulation-distance": "2"}, files, func(s *server.Server) {
		s.WorldDir = root
		s.ViewDistance, s.SimulationDistance = 2, 2
		for _, actor := range actors {
			s.SetOpLevel(actor, 4)
		}
	})
	return tg, root
}

func requirePaintedMap(t *testing.T, root string, id int32, plane []byte) {
	t.Helper()
	f, err := os.Open(nativeMapTestPath(root, fmt.Sprint(id)))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	raw, err := readGzipNBTBlackbox(f)
	if err != nil {
		t.Fatal(err)
	}
	obj, _ := raw.(map[string]any)
	data, _ := obj["data"].(map[string]any)
	colors, _ := data["colors"].([]byte)
	if len(colors) != 128*128 || !bytes.Equal(plane, colors) {
		t.Fatalf("map %d saved %x, wire %x", id, sha256.Sum256(colors), sha256.Sum256(plane))
	}
}

type heldMapPlane struct {
	id      int32
	scale   byte
	pixels  [128 * 128]byte
	packets []lockedMapWirePacket
	hashes  []string
	initial []byte
}

func (m *heldMapPlane) consume(t *testing.T, q conformance.Packet) {
	t.Helper()
	if q.ID != server.LatestVersion().IDs.PlayMapItemData {
		return
	}
	u := readLockedMapWirePacket(t, q.Data)
	first := len(m.packets) == 0
	if first {
		m.initial = bytes.Clone(q.Data)
	}
	if u.id != m.id || u.scale != m.scale || u.locked || u.width == 0 || first != u.complete() || first != u.decorationsPresent ||
		len(u.colors) != int(u.width)*int(u.height) || int(u.x)+int(u.width) > 128 || int(u.y)+int(u.height) > 128 {
		t.Fatalf("map %d update %d malformed header %x", m.id, len(m.packets), q.Data[:min(len(q.Data), 19)])
	}
	if first && len(u.decorations) != 1 {
		t.Fatalf("expected player marker: %#v", u.decorations)
	}
	for row := 0; row < int(u.height); row++ {
		start := 128*(int(u.y)+row) + int(u.x)
		copy(m.pixels[start:start+int(u.width)], u.colors[row*int(u.width):])
	}
	m.packets = append(m.packets, u)
	m.hashes = append(m.hashes, fmt.Sprintf("%x", sha256.Sum256(q.Data)))
	t.Logf("map %d frame %d (%d,%d) %dx%d %s", u.id, len(m.packets), u.x, u.y, u.width, u.height, m.hashes[len(m.hashes)-1])
}

func (m *heldMapPlane) watch(p *entityReachProbe, commands ...string) {
	p.t.Helper()
	receive := func(q conformance.Packet) { m.consume(p.t, q) }
	for i, cmd := range commands {
		key := "commands.item.entity.set.success.single"
		switch {
		case strings.HasPrefix(cmd, "fill "):
			key = "commands.fill.success"
		case strings.HasPrefix(cmd, "setblock "):
			key = "commands.setblock.success"
		}
		notePowerCommand(p.t, p.ctx, p.client, cmd, key, fmt.Sprintf("paint-%d-%d-%d", m.id, len(m.packets), i), receive)
	}
	// Every column has had an opportunity to run on at least one of 16
	// distinct player frames. A clock read consumes all intervening packets.
	for range 9 {
		waitInventoryFrames(p, receive)
	}
}

func (m *heldMapPlane) check(t *testing.T, hash string) {
	t.Helper()
	if len(m.packets) == 0 {
		t.Fatalf("map %d missing", m.id)
	}
	if got := fmt.Sprintf("%x", sha256.Sum256(m.pixels[:])); got != hash {
		t.Fatalf("map %d pixels %s, want %s", m.id, got, hash)
	}
}

func TestHeldMapTerrainParity(t *testing.T) {
	const actor = "HeldPlane"
	tg, root := startHeldMaps(t, "minecraft:overworld", 0, []int8{0}, actor)
	defer tg.cleanup()
	for _, host := range []struct{ name, addr, dir string }{{"vanilla", tg.vanilla, filepath.Join(vanillaDirForDebug, "world")}, {"mc-go", tg.mcgo, root}} {
		t.Run(host.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
			defer cancel()
			c := compactSaveOpen(t, ctx, host.addr, 776, actor)
			placeNoteUsePlayer(t, ctx, c, [3]float64{8.5, -60, .5})
			d := &movingBorderDriver{t: t, ctx: ctx, client: c}
			movingBorderReply(t, d.command("tick freeze"), "commands.tick.status.frozen")
			movingBorderReply(t, d.command("gamemode survival"), "commands.gamemode.success.self")
			age := d.age()
			p := &entityReachProbe{movingBorderDriver: d}
			enableInventoryClock(p)
			m := &heldMapPlane{id: 12}
			m.watch(p, "item replace entity @s hotbar.0 with minecraft:filled_map[map_id=12]")
			m.check(t, "91e69faaa9b6e93a7ad72921e02f6cbac0561e7c0af1e844e9dd5008ceebd30d")
			if len(m.hashes) != 2 || m.hashes[0] != "3860b9c7465e7576d6e50140fdda29f6450e2b91fad3c310ceb5fb4e044c85b4" || m.hashes[1] != "3761f1c35b08f8a357f6be2c6710672f90acb8bcfd09c6567602ed1b9f820885" {
				t.Fatalf("expected initial frame and western strip, got %v", m.hashes)
			}
			m.watch(p, "fill -8 -60 -8 3 -60 4 stone", "fill -7 -59 -7 -5 -59 2 red_wool", "setblock 2 -59 3 glass", "fill 12 -61 -4 18 -61 2 water", "fill 14 -63 -3 17 -62 0 water", "setblock 7 -60 -4 oak_slab[waterlogged=true]")
			const edited = "71e5f983c6a48f7954c65f132e34fce0a75959528f290f940c5ceeed162660a0"
			m.check(t, edited)
			save := func() {
				t.Helper()
				movingBorderReply(t, p.command("save-all flush"), "commands.save.success")
				requirePaintedMap(t, host.dir, m.id, m.pixels[:])
				d.expectAge(age)
			}
			save()
			// Leave another copy in the bag so moving between hands cannot
			// discard the live map viewer. Edits wait for the next hand tick.
			count := len(m.packets)
			m.watch(p, "item replace entity @s inventory.0 with minecraft:filled_map[map_id=12]", "item replace entity @s hotbar.0 with minecraft:air", "fill -8 -60 -8 3 -58 4 air")
			if len(m.packets) != count {
				t.Fatal("unselected copy painted terrain")
			}
			m.check(t, edited)
			save()
			m.watch(p, "item replace entity @s weapon.offhand with minecraft:filled_map[map_id=12]")
			m.check(t, "a5b127be6b9a8369aa998afe3bca250abb134cb7366b42e6b00c3478eeffc3d6")
			// The hand's scan phase depends on how many player frames ran
			// during setup. A sweep that starts inside the edit sends its
			// eastern suffix first, then the remaining western columns.
			pieces := m.packets[count:]
			if len(pieces) < 1 || len(pieces) > 2 {
				t.Fatalf("offhand rectangles %d", len(pieces))
			}
			right := 68
			for _, part := range pieces {
				if int(part.x)+int(part.width) != right || part.x < 56 || part.y != 56 || part.height != 14 || !bytes.Equal(part.colors, bytes.Repeat([]byte{5}, int(part.width)*14)) {
					t.Fatalf("unexpected offhand rectangle (%d,%d) %dx%d ending at %d", part.x, part.y, part.width, part.height, right)
				}
				right = int(part.x)
			}
			if right != 56 {
				t.Fatalf("missed columns 56 through %d", right-1)
			}
			if len(pieces) == 1 && m.hashes[count] != "e594f91941cc2337591651c7c0eaa9b22ed66a3da69cfd7f8314d697731b1427" {
				t.Fatalf("offhand packet %s", m.hashes[count])
			}
			save()
		})
	}
}

func TestHeldMapScaleParity(t *testing.T) {
	const actor = "ZoomPlane"
	tg, root := startHeldMaps(t, "minecraft:overworld", 0, []int8{0, 1, 2, 3, 4}, actor)
	defer tg.cleanup()
	for _, host := range []struct{ name, addr, dir string }{{"vanilla", tg.vanilla, filepath.Join(vanillaDirForDebug, "world")}, {"mc-go", tg.mcgo, root}} {
		t.Run(host.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
			defer cancel()
			c := compactSaveOpen(t, ctx, host.addr, 776, actor)
			placeNoteUsePlayer(t, ctx, c, [3]float64{-19.625, -60, -7.75})
			d := &movingBorderDriver{t: t, ctx: ctx, client: c}
			movingBorderReply(t, d.command("tick freeze"), "commands.tick.status.frozen")
			movingBorderReply(t, d.command("gamemode survival"), "commands.gamemode.success.self")
			age := d.age()
			p := &entityReachProbe{movingBorderDriver: d}
			enableInventoryClock(p)
			// Golden color planes and raw frame bodies from a 26.2 server.
			cases := []struct{ pixels, initial, remaining string }{
				{"d532c5d3351b0870f833d9ca63df2f03af45d1ec745791938548259de851ca21", "92823cfed7627b690d08a36e7f340d841cbd29fcc04eea55491e8849413183b2", "3761f1c35b08f8a357f6be2c6710672f90acb8bcfd09c6567602ed1b9f820885"},
				{"7139dc36e4809cc6490fdfd20ab59c0e945bd75481ecdaa0ed9d0e60d5236cbd", "0627f6392961d46479c235d6ef0788d736c9901be6eefa04733fc7164c875e2a", "ea1c0e87ac23ba7e49b23ef46ab7674a0ed33de673b7e79f23c5c4dcba60e58a"},
				{"4ff15777b3f1f01167635fef8efc6ab464042f55e62f510687a1d222e3cd6e55", "6bb9db1dd590358e8e5c8f522ec2f91312cfd40dfc0d45d2bd3c74a90a4e8478", "01e5bffb2cf51ffc0be3f2be858e944d904d3a292dc3f66b3514f97a1d7c44f5"},
				{"c7b564bccb7319ed95de0bf6f8a1e7954e7eabc65f88cfbadcca8cad30f82fb7", "c1b942e18d55934dfe329111b912a71d6a521440e387a63dacc3ded5977aaf31", "741a847e0559ca21c4877adad6216a445a03f96be4cdb3045cb79f82102edb89"},
				{"76f3705e8c226451be27daf4358a183a211659d7cb4024611bd2aa18311ba193", "e1f5d20e1dc615a78a24e8d408aaa06f31fa6376ae47f10a0fc404cb22cae293", "f958fe265db256574b64af66896570eba33485ee51146ea6c170caabe28960bd"},
			}
			setup := []string{"fill 4 -60 -12 19 -51 3 water",
				"fill 8 -57 -11 11 -51 -5 stone",
				"fill 8 -50 -4 12 -50 -2 glass",
				"fill -8 -60 0 -1 -57 3 red_wool",
				"fill -8 -60 4 -1 -57 7 oak_log[axis=x]",
				"fill -18 -60 -13 -17 -60 -12 lava",
				"setblock 5 -50 -4 oak_slab[waterlogged=true]",
				"setblock 5 -50 -3 oak_slab[type=top,waterlogged=true]"}
			var views []*heldMapPlane
			for scale, want := range cases {
				m := &heldMapPlane{id: int32(12 + scale), scale: byte(scale)}
				cmds := append(setup, fmt.Sprintf("item replace entity @s hotbar.0 with minecraft:filled_map[map_id=%d]", m.id))
				setup = nil
				m.watch(p, cmds...)
				m.check(t, want.pixels)
				if len(m.hashes) != 2 || m.hashes[0] != want.initial || m.hashes[1] != want.remaining {
					t.Fatalf("scale %d frame hashes %v", scale, m.hashes)
				}
				views = append(views, m)
			}
			movingBorderReply(t, p.command("save-all flush"), "commands.save.success")
			for _, v := range views {
				requirePaintedMap(t, host.dir, v.id, v.pixels[:])
			}
			d.expectAge(age)
		})
	}
}
