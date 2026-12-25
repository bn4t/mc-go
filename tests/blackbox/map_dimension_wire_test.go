//go:build blackbox

package blackbox

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

type dimensionMapSample struct {
	x, z, rotation      int8
	colors, first, last string
}

func TestHeldMapNetherParity(t *testing.T) {
	compareDimensionMaps(t, "CeilingMaps", "minecraft:the_nether", 0, []dimensionMapSample{
		{-38, -15, 7, "14999fae7d32ea69df847ae1553d2d471863207f131276b6a312c7f29fb1cfd6", "505aa2f7e4715ea932617781a7e98795e1dab1fa2ca2f1bcaeaf85bca29cc2d3", "5a2124cbd17ff0e607a8e4ad7137acc2709c26e12b826cfb481b969f70c3a69f"},
		{-19, -7, 7, "5567c5cba25afe5fe2f6ee25957096f5a9b4eba222aa33b5373ae7052055d982", "377d85818988a87bce29eab778e19bd7c872dcce1995f9ab0cc88d913431022b", "5f1aabe42a4708280c7c34fb9aea438b9beaf2a9195fe3e1a05843e46b378206"},
		{-9, -3, 7, "9a2d01ee17228b7893dc04eaa5f2051c9b75b9c88666b6a14109d14afc9d1335", "d876f409ea29f660233a2d2417d68f408dfc91c5faacb7df995108360fb2e209", "20fedbaedddcdb67795372fa534743385840311c722a227a6a767ddf4552c18a"},
		{-4, -1, 7, "4aa7c9f1cef418c16788d1ae2009d55f84404e69297a6bc7fe46fb199a3027ec", "0fd654a17832e1df370097e06d5559135db8385e727aba075671a906cc46c098", "5f3ee20ddfd46ef3cadb721fb2d08b05205b1bcb171665b11b8b17e33b861704"},
		{-1, 0, 7, "a54406fe114e11b27fbb68d74b3216f35e724299583850259e0b63c91efee899", "c1e72239611f2ec5f544caa647d81c4370efdcf68db22cccbf175d8951e9c4d5", "f7d86ed6248b12803d960aab8bcdaa9c6b0f2f6626ae9ac391ffa99cad3e54f9"},
	})
}

func TestHeldMapEndParity(t *testing.T) {
	// The fixture sits in the void between the central island and the
	// outer islands so its visible surfaces all come from explicit edits.
	compareDimensionMaps(t, "VoidSurvey", "minecraft:the_end", 512, []dimensionMapSample{
		{-38, -15, 8, "589c55aa3e86f2ec8cdd5e01f60fd5375f1f250150644a31cf0b65e58104299c", "e5652ae7167f2c61b931e63ccfce47edc9f68e39624edea514e4bc5e9cea1fe6", "bd4f336cbd470502f8b22230be95f17f54e27d44d0556a8dff1b4ed9a179e875"},
		{-19, -7, 8, "6b81b74c1657d7357bf0337b8e769478c720f563f00c2c43b29e03a3d9cb7be4", "6cbf149cc4ee39bb8a54f0e61b20134f91b88bbbc19486eb4b518c0a69c19609", "17bde3e7de8e25bd5738903255a5070e3f11dd3660dc66d1e34522e2a149d78c"},
		{-9, -3, 8, "8e063b2ce32372f78ac75896adb64092705fa33e014df9e6995a14742eda14a7", "dc595666d1037b8098647cb2d0a16c15cb8f7ecdf78fc6f3d8ddf1f36e708c25", "f75531edc72644ff4f5365dc87dc29812cf8aa3c75983a38d8cd13a60e8a9ab3"},
		{-4, -1, 8, "45347043f999dbff4e48a2034d4269ff60f02b3eeb3ebe7f0f625e7d97b74a44", "8799c330bb380b96e7af5b2e6a1d5a21bb87ef920cacf3a36a8c684383a7742c", "a1b83cc803bb554bb7af213fac21bf3f94f3aea8ff935699ca05996873aa0c95"},
		{-1, 0, 8, "3acddfcfe9f4afa640c65effd9c7754e9d69f85d32ffe204e46e2b8d234aa4f2", "325ed8d0cd77ed2e5e8b43758231aed8b7481b3f80b4ce75e44453560efc2742", "1e09735532bc8b34ffdb23a264f5b4443f27c4541c2ceab834deec6c4bc59785"},
	})
}

func compareDimensionMaps(t *testing.T, actor, dimension string, centerX int32, cases []dimensionMapSample) {
	t.Helper()
	tg, root := startHeldMaps(t, dimension, centerX, []int8{0, 1, 2, 3, 4}, actor)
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
			moveMapCarrier(t, d, dimension, [3]float64{float64(centerX) - 19.625, 162, -7.75})
			age := d.age()
			p := &entityReachProbe{movingBorderDriver: d}
			enableInventoryClock(p)
			if dimension == "minecraft:the_end" {
				for _, cmd := range []string{
					"fill 483 60 -15 510 61 6 end_stone",
					"fill 485 62 -12 503 65 -6 obsidian",
					"fill 493 65 -12 500 65 -7 magenta_wool",
					"fill 489 59 -21 493 64 -18 water",
				} {
					movingBorderReply(t, p.command(cmd), "commands.fill.success")
				}
			}
			var views []*heldMapPlane
			for scale, want := range cases {
				m := &heldMapPlane{id: int32(12 + scale), scale: byte(scale)}
				m.watch(p, fmt.Sprintf("item replace entity @s hotbar.0 with minecraft:filled_map[map_id=%d]", m.id))
				m.check(t, want.colors)
				if len(m.packets) != 2 || m.hashes[1] != want.last {
					t.Fatalf("scale %d patches %v", scale, m.hashes)
				}
				rotation := want.rotation
				first := m.initial
				if dimension == "minecraft:the_nether" {
					// The server's age at freeze varies between runs. Check this
					// marker first, then normalize only its heading to the capture.
					phase := int32(age / 10)
					rotation = int8((phase*phase*34187121 + phase*121) >> 15 & 15)
					prefix := []byte{byte(m.id), byte(scale), 0, 1, 1, 0, byte(want.x), byte(want.z), byte(rotation), 0}
					if !bytes.HasPrefix(first, prefix) {
						t.Fatalf("age %d header %x want %x", age, first[:min(len(first), 10)], prefix)
					}
					first[8] = byte(want.rotation)
				}
				if !lockedMapPlayerDots(m.packets[0], [][3]int8{{want.x, want.z, rotation}}) {
					t.Fatalf("age %d scale %d markers %+v", age, scale, m.packets[0].decorations)
				}
				if h := fmt.Sprintf("%x", sha256.Sum256(first)); h != want.first {
					t.Fatalf("scale %d first packet %s want %s", scale, h, want.first)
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
