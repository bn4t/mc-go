//go:build blackbox

package blackbox

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestBossbarNativeSaveParity(t *testing.T) {
	const actor, observer = "BarNative", "BarObserver"
	goWorld := filepath.Join(t.TempDir(), "world")
	props := map[string]string{"view-distance": "2", "simulation-distance": "2"}
	ops := map[string]string{"ops.json": opsJSONFor(actor, observer)}
	targets := requireBlackboxFiles(t, props, ops, func(s *server.Server) {
		s.WorldDir = goWorld
		s.SetOpLevel(actor, 4)
		s.SetOpLevel(observer, 4)
	})
	defer targets.cleanup()
	toGo, toVanilla := filepath.Join(t.TempDir(), "world"), t.TempDir()
	for _, target := range []struct{ name, addr, world string }{
		{"vanilla", targets.vanilla, filepath.Join(vanillaDirForDebug, "world")},
		{"mc-go", targets.mcgo, goWorld},
	} {
		t.Run(target.name, func(t *testing.T) {
			peer := openChatTestPeer(t, target.addr, actor)
			for _, step := range []struct{ command, receipt string }{
				{`bossbar add test:trip {text:"Journey",color:"gold",bold:true}`, "commands.bossbar.create.success"},
				{"bossbar set test:trip max 80", "commands.bossbar.set.max.success"},
				{"bossbar set test:trip value 23", "commands.bossbar.set.value.success"},
				{"bossbar set test:trip color blue", "commands.bossbar.set.color.success"},
				{"bossbar set test:trip style notched_12", "commands.bossbar.set.style.success"},
				{"bossbar set test:trip players @s", "commands.bossbar.set.players.success.some"},
				{`bossbar add test:hidden "Later"`, "commands.bossbar.create.success"},
				{"bossbar set test:hidden visible false", "commands.bossbar.set.visible.success.hidden"},
				{"bossbar set test:hidden players @s", "commands.bossbar.set.players.success.some"},
			} {
				movingBorderReply(t, capturePlayCommand(t, peer, step.command), step.receipt)
			}
			movingBorderReply(t, capturePlayCommand(t, peer, "save-all flush"), "commands.save.success")
			checkBossbarSave(t, target.world, actor, false)
			if err := peer.Close(); err != nil {
				t.Fatal(err)
			}
			waitForNoOnlinePlayers(t, target.addr)
			watcher := openChatTestPeer(t, target.addr, observer)
			movingBorderReply(t, capturePlayCommand(t, watcher, "bossbar get test:trip players"), "commands.bossbar.get.players.none")
			movingBorderReply(t, capturePlayCommand(t, watcher, "save-all flush"), "commands.save.success")
			checkBossbarSave(t, target.world, actor, false)
			if target.name == "vanilla" {
				cpWorld(t, target.world, toGo)
			} else {
				cpWorld(t, target.world, filepath.Join(toVanilla, "world"))
			}
		})
	}
	if t.Failed() {
		return
	}
	targets.cleanup()
	seedBossbarFlags(t, toGo)
	seedBossbarFlags(t, filepath.Join(toVanilla, "world"))
	t.Run("vanilla-to-go", func(t *testing.T) {
		s, addr, stop := nativeSavePublicServer(t, toGo)
		defer stop()
		s.SetOpLevel(actor, 4)
		checkColdBossbars(t, addr, toGo, actor, observer)
	})
	t.Run("go-to-vanilla", func(t *testing.T) {
		port, ok := freePort()
		if !ok {
			t.Fatal("no loopback port for official readback")
		}
		addr, stop := startVanillaInDir(t, blackboxJar(t), port, props, ops, toVanilla)
		defer stop()
		checkColdBossbars(t, addr, filepath.Join(toVanilla, "world"), actor, observer)
	})
}

func checkBossbarSave(t *testing.T, world, actor string, hiddenShown bool) {
	t.Helper()
	uuid := server.OfflineUUID(actor)
	players := nbt.List{Elem: nbt.TagIntArray, Items: []any{[]int32{
		int32(binary.BigEndian.Uint32(uuid[0:4])), int32(binary.BigEndian.Uint32(uuid[4:8])),
		int32(binary.BigEndian.Uint32(uuid[8:12])), int32(binary.BigEndian.Uint32(uuid[12:16])),
	}}}
	hidden := map[string]any{"Name": "Later", "Players": players}
	if hiddenShown {
		hidden["Visible"] = int8(1)
		hidden["DarkenScreen"] = int8(1)
		hidden["CreateWorldFog"] = int8(1)
	}
	want := map[string]any{
		"DataVersion": int32(4903),
		"data": map[string]any{
			"test:hidden": hidden,
			"test:trip": map[string]any{
				"Name":    map[string]any{"text": "Journey", "color": "gold", "bold": int8(1)},
				"Visible": int8(1), "Value": int32(23), "Max": int32(80),
				"Color": "blue", "Overlay": "notched_12", "Players": players,
			},
		},
	}
	if got := readBossbarSave(t, world); !reflect.DeepEqual(got, want) {
		t.Errorf("bossbar save = %#v, want %#v", got, want)
	}
}

func checkColdBossbars(t *testing.T, addr, world, actor, observer string) {
	t.Helper()
	watcher := openChatTestPeer(t, addr, observer)
	for _, p := range watcher.InitialPackets() {
		if p.ID == 0x09 {
			t.Fatalf("nonmember received opening Boss Event %x", p.Data)
		}
	}
	peer := openChatTestPeer(t, addr, actor)
	tripName := map[string]any{"text": "Journey", "color": "gold", "bold": int8(1)}
	trip := assertBossbarAdd(t, peer.InitialPackets(), tripName, float32(23)/80, 1, 3, 0)
	movingBorderReply(t, capturePlayCommand(t, peer, "bossbar get test:trip players"), "commands.bossbar.get.players.some")
	packets := capturePlayCommand(t, peer, "bossbar set test:hidden visible true", 0x09)
	movingBorderReply(t, packets, "commands.bossbar.set.visible.success.visible")
	hidden := assertBossbarAdd(t, packets, "Later", 0, 6, 0, 5)
	if trip == hidden {
		t.Fatal("both restored bossbars share a packet UUID")
	}
	movingBorderReply(t, capturePlayCommand(t, peer, "save-all flush"), "commands.save.success")
	checkBossbarSave(t, world, actor, true)

	packets = capturePlayCommand(t, peer, "bossbar set test:trip players", 0x09)
	movingBorderReply(t, packets, "commands.bossbar.set.players.success.none")
	var removals int
	for _, p := range packets {
		if p.ID == 0x09 {
			removals++
			if !bytes.Equal(p.Data, append(trip[:], 1)) {
				t.Fatalf("bossbar removal = %x, want saved trip UUID and op 1", p.Data)
			}
		}
	}
	if removals != 1 {
		t.Fatalf("bossbar removals = %d, want one", removals)
	}
	for _, id := range []string{"test:trip", "test:hidden"} {
		movingBorderReply(t, capturePlayCommand(t, peer, "bossbar remove "+id), "commands.bossbar.remove.success")
	}
	movingBorderReply(t, capturePlayCommand(t, peer, "save-all flush"), "commands.save.success")
	if got := readBossbarSave(t, world)["data"]; !reflect.DeepEqual(got, map[string]any{}) {
		t.Errorf("saved bossbars after deletion = %#v, want empty compound", got)
	}
}

func assertBossbarAdd(t *testing.T, packets []conformance.Packet, title any, progress float32, color, style int32, wantFlags byte) [16]byte {
	t.Helper()
	var id [16]byte
	var count int
	for _, p := range packets {
		if p.ID != 0x09 { // Protocol 776 Boss Event.
			continue
		}
		count++
		r := protocol.NewPacketReader(p.Data)
		gotID, idErr := r.UUID()
		op, opErr := r.VarInt()
		gotTitle, titleErr := r.UnnamedTag()
		gotProgress, progressErr := r.Float()
		gotColor, colorErr := r.VarInt()
		gotStyle, styleErr := r.VarInt()
		flags, flagsErr := r.Byte()
		if idErr != nil || opErr != nil || titleErr != nil || progressErr != nil || colorErr != nil || styleErr != nil || flagsErr != nil ||
			op != 0 || gotProgress != progress || gotColor != color || gotStyle != style || flags != wantFlags ||
			!reflect.DeepEqual(gotTitle, title) || r.Remaining() != 0 {
			t.Fatalf("bad opening bossbar: id=%x op=%d title=%#v progress=%g color=%d style=%d flags=%d", gotID, op, gotTitle, gotProgress, gotColor, gotStyle, flags)
		}
		id = gotID
	}
	if count != 1 || id == ([16]byte{}) {
		t.Fatalf("bossbar count=%d UUID=%x, want one nonzero UUID", count, id)
	}
	return id
}

// The command exposes visibility, but the two rendering flags are only
// seeded on the copied worlds so the native and Go readers see the same input.
func seedBossbarFlags(t *testing.T, world string) {
	t.Helper()
	root := readBossbarSave(t, world)
	hidden := root["data"].(map[string]any)["test:hidden"].(map[string]any)
	hidden["DarkenScreen"] = int8(1)
	hidden["CreateWorldFog"] = int8(1)
	var raw bytes.Buffer
	w := gzip.NewWriter(&raw)
	if err := nbt.WriteNamed(w, "", root); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(world, "data", "minecraft", "custom_boss_events.dat"), raw.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
}

func readBossbarSave(t *testing.T, world string) map[string]any {
	t.Helper()
	f, err := os.Open(filepath.Join(world, "data", "minecraft", "custom_boss_events.dat"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	root, err := readGzipNBTBlackbox(f)
	if err != nil {
		t.Fatal(err)
	}
	result, _ := root.(map[string]any)
	return result
}
