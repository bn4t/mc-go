//go:build blackbox

package blackbox

import (
	"compress/gzip"
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

func TestColdGlideNativeSaveParity(t *testing.T) {
	jar := blackboxJar(t)
	seed := filepath.Join(t.TempDir(), "world")
	cases := []struct {
		name         string
		flag         any
		openingGlide bool
		equipped     bool
	}{
		{"GlideEquipped", int8(1), true, true},
		{"GlideEmpty", int8(1), true, false},
		{"GlideShortWide", int16(256), false, false},
		{"GlideLongLow", int64(4294967297), true, false},
		{"GlideNegHalf", float32(-.5), true, false},
		{"GlideText", "true", false, false},
	}
	var names []string
	for _, fixture := range cases {
		names = append(names, fixture.name)
		writeColdGlidePlayer(t, seed, fixture.name, fixture.flag, fixture.equipped)
	}
	startOfficial := func(t *testing.T, dir string) (string, func()) {
		t.Helper()
		port, ok := freePort()
		if !ok {
			t.Skip("loopback port unavailable")
		}
		addr, console, wait := vanillaConsole(t, jar, port,
			map[string]string{"view-distance": "2", "simulation-distance": "2", "generate-structures": "false"},
			map[string]string{"ops.json": opsJSONFor(names...)}, dir)
		console("tick freeze")
		return addr, func() {
			console("stop")
			if code := wait(); code != 0 {
				t.Fatalf("vanilla exited %d:\n%s", code, vanillaLogTailText(dir))
			}
		}
	}
	run := func(t *testing.T, addr, dir string, readback bool) {
		t.Helper()
		for _, fixture := range cases {
			t.Run(fixture.name, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(t.Context(), 50*time.Second)
				defer cancel()
				client := compactSaveOpen(t, ctx, addr, server.ProtocolVersion, fixture.name)
				defer client.Close()
				wantOpening := fixture.openingGlide && (!readback || fixture.equipped)
				checkColdGlideOpening(t, client, wantOpening)
				driver := movingBorderDriver{t: t, ctx: ctx, client: client}
				bit := "0b"
				if fixture.equipped {
					bit = "1b"
				}
				const token = "cold-glide-state"
				command := `execute if data entity @s {FallFlying:` + bit + `} run tellraw @s "` + token + `"`
				deadline := time.Now().Add(10 * time.Second)
				for {
					packets := driver.command(command)
					if slices.ContainsFunc(packets, func(p conformance.Packet) bool { return compactSaveLiteralToken(p, token) }) {
						break
					}
					if time.Now().After(deadline) {
						t.Fatalf("live FallFlying did not reach %s", bit)
					}
				}
				movingBorderReply(t, driver.command("save-all flush"), "commands.save.success")
				saved := readPlayerSaveNBT(t, dir, fixture.name)
				var want int8
				if fixture.equipped {
					want = 1
				}
				if got := saved["FallFlying"]; got != want {
					t.Errorf("saved FallFlying = %T(%v), want int8(%d)", got, got, want)
				}
				equipment, _ := saved["equipment"].(map[string]any)
				chest, _ := equipment["chest"].(map[string]any)
				if fixture.equipped && (chest["id"] != "minecraft:elytra" || chest["count"] != int32(1)) {
					t.Errorf("saved chest = %#v, want one elytra", chest)
				}
				if _, present := saved["equipment"]; !fixture.equipped && present {
					t.Errorf("saved equipment = %#v, want key omitted for unequipped player", saved["equipment"])
				}
			})
		}
	}

	t.Run("vanilla", func(t *testing.T) {
		dir := t.TempDir()
		worldDir := filepath.Join(dir, "world")
		cpWorld(t, seed, worldDir)
		addr, stop := startOfficial(t, dir)
		defer stop()
		run(t, addr, worldDir, false)
	})
	goWorld := filepath.Join(t.TempDir(), "world")
	if !t.Run("mc-go", func(t *testing.T) {
		cpWorld(t, seed, goWorld)
		s, addr, stop := nativeSavePublicServer(t, goWorld)
		defer stop()
		for _, name := range names {
			s.SetOpLevel(name, 4)
		}
		run(t, addr, goWorld, false)
	}) {
		return
	}
	t.Run("vanilla-readback", func(t *testing.T) {
		dir := t.TempDir()
		worldDir := filepath.Join(dir, "world")
		copyVerifiedNormalColdWorld(t, goWorld, worldDir, "cold glide from mc-go to vanilla")
		addr, stop := startOfficial(t, dir)
		defer stop()
		run(t, addr, worldDir, true)
	})
}

func writeColdGlidePlayer(t *testing.T, dir, actor string, flag any, equipped bool) {
	t.Helper()
	uuid := server.OfflineUUID(actor)
	player := map[string]any{
		"DataVersion":    int32(world.DataVersion26_2),
		"Dimension":      "minecraft:overworld",
		"UUID":           coldMotionUUIDNBT(uuid),
		"Pos":            nbt.List{Elem: nbt.TagDouble, Items: []any{0.5, 170.5, 0.5}},
		"Rotation":       nbt.List{Elem: nbt.TagFloat, Items: []any{float32(23), float32(-13)}},
		"OnGround":       int8(0),
		"FallFlying":     flag,
		"Health":         float32(20),
		"playerGameType": int32(server.GameModeSurvival),
	}
	if equipped {
		player["equipment"] = map[string]any{"chest": map[string]any{"id": "minecraft:elytra", "count": int32(1)}}
	}
	writeColdNativePlayer(t, dir, actor, player)
}

func writeColdNativePlayer(t *testing.T, dir, actor string, player map[string]any) {
	t.Helper()
	playerDir := filepath.Join(dir, "players", "data")
	if err := os.MkdirAll(playerDir, 0o700); err != nil {
		t.Fatal(err)
	}
	name := server.DashUUID(server.OfflineUUID(actor)) + ".dat"
	save, err := os.Create(filepath.Join(playerDir, name))
	if err != nil {
		t.Fatal(err)
	}
	defer save.Close()
	zip := gzip.NewWriter(save)
	if err := nbt.WriteNamed(zip, "", player); err != nil {
		t.Fatal(err)
	}
	if err := zip.Close(); err != nil {
		t.Fatal(err)
	}
}

func checkColdGlideOpening(t *testing.T, client *conformance.PlayClient, want bool) {
	t.Helper()
	var gliding bool
	for _, p := range client.InitialPackets() {
		if p.ID == server.IDPlaySetHealth {
			break
		}
		if p.ID != server.IDPlayEntityMetadata {
			continue
		}
		r := protocol.NewPacketReader(p.Data)
		id, err := r.VarInt()
		if err != nil {
			t.Fatal(err)
		}
		if id != client.EntityID {
			continue
		}
		for {
			idx, err := r.Byte()
			if err != nil {
				t.Fatal(err)
			}
			if idx == 0xff {
				break
			}
			kind, err := r.VarInt()
			if err != nil {
				t.Fatal(err)
			}
			if idx == 0 {
				value, err := r.Byte()
				if kind != 0 || err != nil {
					t.Fatalf("opening shared flags serializer %d, %v", kind, err)
				}
				gliding = value&0x80 != 0
				break
			}
			if kind < 0 || kind > 255 || !skipMetaVal(r, byte(kind)) {
				t.Fatalf("unsupported metadata serializer %d at index %d", kind, idx)
			}
		}
	}
	if got := gliding; got != want {
		t.Fatalf("opening glide flag = %t, want %t before health", got, want)
	}
}
