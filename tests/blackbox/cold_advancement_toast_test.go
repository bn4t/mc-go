//go:build blackbox

package blackbox

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

const (
	toastObservationPlayer = "ColdToastProbe"
	toastObservationID     = "minecraft:story/mine_diamond"
)

// TestColdAdvancementToastParity checks Diamonds as a live award and as
// existing progress in the same saved profile's cold-join reset.
func TestColdAdvancementToastParity(t *testing.T) {
	jar := blackboxJar(t)
	if os.Getenv(targetProp) != "" {
		t.Skip("cold advancement parity requires private local saves and restarts")
	}
	port := func(t *testing.T) int {
		t.Helper()
		p, ok := freePort()
		if !ok {
			t.Skip("loopback binds blocked in this environment")
		}
		return p
	}

	t.Run("vanilla", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
		defer cancel()
		dir, listen := t.TempDir(), port(t)
		addr, say, wait := vanillaConsole(t, jar, listen,
			map[string]string{"view-distance": "2", "simulation-distance": "2", "gamemode": "creative"},
			map[string]string{"ops.json": opsJSONFor(toastObservationPlayer)}, dir)
		observeColdAdvancementToast(t, ctx, addr, true)
		say("save-all flush")
		say("stop")
		if code := wait(); code != 0 {
			t.Fatalf("first vanilla stop exited %d", code)
		}
		checkColdToastSavedProfile(t, filepath.Join(dir, "world"))
		addr, say, wait = vanillaConsoleExisting(t, jar, listen, dir)
		observeColdAdvancementToast(t, ctx, addr, false)
		say("stop")
		if code := wait(); code != 0 {
			t.Fatalf("cold vanilla stop exited %d", code)
		}
	})

	t.Run("mc-go", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
		defer cancel()
		dir := t.TempDir()
		worldDir := filepath.Join(dir, "world")
		var instance *server.Server
		start := func() string {
			return startMcGoCfg(t, port(t), func(s *server.Server) {
				s.ServerDir, s.WorldDir = dir, worldDir
				s.ViewDistance, s.SimulationDistance = 2, 2
				s.GameMode = server.GameModeCreative
				s.OpsRequired = true
				s.SetOpLevel(toastObservationPlayer, 4)
				instance = s
			})
		}
		observeColdAdvancementToast(t, ctx, start(), true)
		if err := instance.SaveWorld(); err != nil {
			t.Fatal(err)
		}
		instance.Stop()
		checkColdToastSavedProfile(t, worldDir)
		observeColdAdvancementToast(t, ctx, start(), false)
		instance.Stop()
	})
}

func checkColdToastSavedProfile(t *testing.T, worldDir string) {
	t.Helper()
	uuid := server.DashUUID(server.OfflineUUID(toastObservationPlayer))
	raw, err := os.ReadFile(filepath.Join(worldDir, "players", "advancements", uuid+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var entries map[string]json.RawMessage
	if err := json.Unmarshal(raw, &entries); err != nil {
		t.Fatal(err)
	}
	var entry struct {
		Criteria map[string]string
		Done     bool
	}
	if err := json.Unmarshal(entries[toastObservationID], &entry); err != nil || !entry.Done || entry.Criteria["diamond"] == "" {
		t.Fatalf("saved Diamonds progress for %s: done=%t criteria=%v error=%v", uuid, entry.Done, entry.Criteria, err)
	}

	player := readPlayerSaveNBT(t, worldDir, toastObservationPlayer)
	inventory, _ := player["Inventory"].(nbt.List)
	for _, value := range inventory.Items {
		item, _ := value.(map[string]any)
		if item["Slot"] == int8(0) && item["id"] == "minecraft:diamond" && item["count"] == int32(7) {
			t.Logf("saved UUID=%s diamond criterion=%q done=%t inventory hotbar.0=diamond×7", uuid, entry.Criteria["diamond"], entry.Done)
			return
		}
	}
	t.Fatalf("saved UUID %s did not retain seven diamonds in hotbar.0", uuid)
}

type coldToastPacket struct {
	at, bytes, definitions, progress, removed int
	reset, show, targetDef, display, done     bool
	displayFlags                              int32
	targetCriteria                            int
}

type coldToastTrace struct {
	t           *testing.T
	ctx         context.Context
	client      *conformance.PlayClient
	objective   string
	at          int
	inventoryAt int
	frameAt     int
	frame       int32
	markers     []string
	updates     []coldToastPacket
}

func (p *coldToastTrace) observe(packet conformance.Packet) {
	p.t.Helper()
	p.at++
	switch packet.ID {
	case server.IDPlayContainerContent:
		p.markers = append(p.markers, fmt.Sprintf("%d:%#x", p.at, packet.ID))
		if p.inventoryAt == 0 {
			p.inventoryAt = p.at
		}
	case server.IDPlayJoinGame, server.IDPlaySyncPos, server.IDPlayRecipeBookSet,
		server.IDPlayRecipeBookAdd, server.IDPlaySetHealth, server.IDPlayChunkBatchDone, server.IDPlayUpdateAttributes:
		p.markers = append(p.markers, fmt.Sprintf("%d:%#x", p.at, packet.ID))
	case server.IDPlaySystemChatCB:
		if key := chatKey(packet.Data); strings.HasPrefix(key, "chat.type.advancement.") {
			p.markers = append(p.markers, fmt.Sprintf("%d:%s", p.at, key))
		}
	case server.IDPlayUpdateScore:
		r := protocol.NewPacketReader(packet.Data)
		holder, a := r.String()
		objective, b := r.String()
		value, c := r.VarInt()
		if err := errors.Join(a, b, c); err != nil {
			p.t.Fatalf("Play Time score: %v", err)
		}
		if holder == toastObservationPlayer && objective == p.objective && value > p.frame {
			p.frame = value
			if p.frameAt == 0 {
				p.frameAt = p.at
			}
		}
	case server.IDPlayUpdateAdvance:
		f := advFlush{defs: map[string][]byte{}, prog: map[string]map[string]bool{}, removed: map[string]bool{}}
		decodeUpdateAdv(p.t, packet.Data, &f)
		definitions := map[string]displayedAdvancementProbe{}
		decodeDisplayedAdvancementPacketMatching(p.t, packet.Data, definitions, func(id string) bool { return id == toastObservationID })
		target, seen := definitions[toastObservationID]
		update := coldToastPacket{
			at: p.at, bytes: len(packet.Data), definitions: len(f.defs), progress: len(f.prog), removed: len(f.removed),
			reset: packet.Data[0] != 0, show: packet.Data[len(packet.Data)-1] != 0,
			targetDef: seen, display: target.Display, displayFlags: target.Flags, done: f.prog[toastObservationID]["diamond"],
			targetCriteria: len(f.prog[toastObservationID]),
		}
		p.updates = append(p.updates, update)
		p.t.Logf("adv[%d] bytes=%d reset=%t show=%t definitions=%d progress=%d removed=%d Diamonds definition=%t display=%t flags=%#x toastBit=%t criterion=%v",
			update.at, update.bytes, update.reset, update.show, update.definitions, update.progress, update.removed,
			update.targetDef, update.display, update.displayFlags, update.displayFlags&2 != 0, f.prog[toastObservationID])
	}
}

func (p *coldToastTrace) fence(label string, receive func(conformance.Packet)) {
	p.t.Helper()
	ctx, cancel := context.WithTimeout(p.ctx, 15*time.Second)
	defer cancel()
	err := compactSaveFence(ctx, p.client, "toast-observation-"+label, func(packet conformance.Packet) {
		p.observe(packet)
		if receive != nil {
			receive(packet)
		}
	})
	if err != nil {
		p.t.Fatalf("%s fence: %v", label, err)
	}
	p.markers = append(p.markers, fmt.Sprintf("%d:%s", p.at, label))
}

func (p *coldToastTrace) command(label, command, want string) {
	p.t.Helper()
	if err := p.client.Command(command); err != nil {
		p.t.Fatal(err)
	}
	var seen bool
	p.fence(label, func(packet conformance.Packet) {
		seen = seen || packet.ID == server.IDPlaySystemChatCB && chatKey(packet.Data) == want
	})
	if !seen {
		p.t.Fatalf("%s missing command receipt %s", label, want)
	}
}

func (p *coldToastTrace) frames(label string) {
	p.t.Helper()
	start := p.frame
	ctx, cancel := context.WithTimeout(p.ctx, 15*time.Second)
	defer cancel()
	_, err := p.client.WaitPacket(ctx, func(packet conformance.Packet) bool {
		p.observe(packet)
		if start == 0 {
			start = p.frame
		}
		return start > 0 && p.frame >= start+3
	})
	if err != nil {
		p.t.Fatalf("%s admitted Play Time after %d: %v", label, start, err)
	}
	p.fence(label, nil)
	p.t.Logf("%s admitted Play Time %d→%d", label, start, p.frame)
}

func (p *coldToastTrace) verifyHeldRecord() {
	p.t.Helper()
	const marker = "toast-inventory-and-criterion"
	if err := p.client.Command(`execute if entity @s[advancements={minecraft:story/mine_diamond=true}] if data entity @s {Inventory:[{Slot:0b,id:"minecraft:diamond",count:7}]} run tellraw @s "` + marker + `"`); err != nil {
		p.t.Fatal(err)
	}
	found := false
	p.fence("live-record", func(packet conformance.Packet) {
		found = found || compactSaveLiteralToken(packet, marker)
	})
	if !found {
		p.t.Fatal("missing live witness for complete Diamonds and seven diamonds in hotbar.0")
	}
}

func checkColdToastPacket(t *testing.T, packet coldToastPacket, count int, reset, diamond bool) {
	t.Helper()
	if packet.reset != reset || !packet.show || packet.definitions != count || packet.progress != count || packet.removed != 0 {
		t.Fatalf("advancement update %+v, want reset=%t show=true and %d definitions/progress", packet, reset, count)
	}
	if diamond {
		if !packet.targetDef || !packet.display || packet.displayFlags != 2 || !packet.done || packet.targetCriteria != 1 {
			t.Fatalf("advancement update %+v lacks the completed Diamonds definition and its toast display", packet)
		}
	} else if packet.targetDef || packet.done || packet.targetCriteria != 0 {
		t.Fatalf("fresh initial update %+v already exposed Diamonds", packet)
	}
}

func observeColdAdvancementToast(t *testing.T, ctx context.Context, addr string, fresh bool) {
	t.Helper()
	label, objective := "cold", "ToastColdFrames"
	if fresh {
		label, objective = "fresh", "ToastNewFrames"
	}
	t.Run(label, func(t *testing.T) {
		client := compactSaveOpen(t, ctx, addr, 776, toastObservationPlayer)
		defer client.Close()
		p := &coldToastTrace{t: t, ctx: ctx, client: client, objective: objective}
		for _, packet := range client.InitialPackets() {
			p.observe(packet)
		}
		p.markers = append(p.markers, fmt.Sprintf("%d:initial-readiness", p.at))
		p.command("create-frame-clock", "scoreboard objectives add "+objective+" minecraft.custom:minecraft.play_time", "commands.scoreboard.objectives.add.success")
		p.command("display-frame-clock", "scoreboard objectives setdisplay sidebar "+objective, "commands.scoreboard.objectives.display.set")
		p.frames("opening")
		t.Logf("opening owner anchors: %v", p.markers)
		if len(p.updates) != 1 {
			t.Fatalf("opening advancement updates %+v, want one reset", p.updates)
		}
		opened := p.updates[0]
		if p.inventoryAt == 0 || p.frameAt == 0 || opened.at <= p.inventoryAt || opened.at >= p.frameAt {
			t.Fatalf("reset at %d, want after initial inventory %d and before observed player frame %d", opened.at, p.inventoryAt, p.frameAt)
		}
		wantUpdates := 1
		if fresh {
			checkColdToastPacket(t, opened, 2, true, false)
			p.command("give-diamonds", "give @s minecraft:diamond 7", "commands.give.success.single")
			p.frames("after-grant")
			wantUpdates = 2
		} else {
			checkColdToastPacket(t, opened, 22, true, true)
		}
		p.verifyHeldRecord()
		p.frames("settled")
		if len(p.updates) != wantUpdates {
			t.Fatalf("settled advancement updates %+v, want %d", p.updates, wantUpdates)
		}
		if fresh {
			checkColdToastPacket(t, p.updates[1], 20, false, true)
		}
		t.Logf("packet order (owner anchors): %v", p.markers)
	})
}
