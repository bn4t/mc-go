//go:build blackbox

package blackbox

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

type restoredRotationSeed struct {
	name string
	pos  [3]float64
	look [2]float32
}

// TestPlayerRestoredRotationParity checks saved player angles at admission
// and retains the later pairing as a control.
func TestPlayerRestoredRotationParity(t *testing.T) {
	if os.Getenv(targetProp) != "" {
		t.Skip("native player-file observation needs embedded mc-go configuration")
	}
	jar := blackboxJar(t)
	actor := restoredRotationSeed{"SavedRotation", [3]float64{1.5, -60, 1.5}, [2]float32{176.25, -14.5}}
	early := restoredRotationSeed{"EarlyTurnWatch", [3]float64{2.5, -60, 1.5}, [2]float32{}}
	late := restoredRotationSeed{"LateTurnWatch", [3]float64{3.5, -60, 1.5}, [2]float32{}}
	for _, endpoint := range []string{"vanilla", "mc-go"} {
		t.Run(endpoint, func(t *testing.T) {
			port, ok := freePort()
			if !ok {
				t.Skip("loopback unavailable")
			}
			dir := t.TempDir()
			worldDir := filepath.Join(dir, "world")
			for _, seed := range []restoredRotationSeed{actor, early, late} {
				writeRestoredRotationSeed(t, worldDir, seed)
			}
			var addr string
			if endpoint == "vanilla" {
				addr, _ = startVanillaInDir(t, jar, port, map[string]string{
					"level-name": "world", "gamemode": "survival", "view-distance": "2", "simulation-distance": "2",
				}, map[string]string{"ops.json": opsJSONFor(early.name, late.name)}, dir)
			} else {
				addr = startMcGoCfg(t, port, func(s *server.Server) {
					s.WorldDir = worldDir
					s.GameMode = server.GameModeSurvival
					s.ViewDistance, s.SimulationDistance = 2, 2
					s.OpsRequired = true
					s.SetOpLevel(early.name, 4)
					s.SetOpLevel(late.name, 4)
				})
			}
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
			defer cancel()
			existing := compactSaveOpen(t, ctx, addr, 776, early.name)
			checkRestoredRotationSync(t, existing, early)
			waitRestoredRotationChunk(t, ctx, existing)
			d := movingBorderDriver{t: t, ctx: ctx, client: existing}
			movingBorderReply(t, d.command("execute if block 1 -61 1 minecraft:grass_block"), "commands.execute.conditional.pass")
			movingBorderReply(t, d.command("tick freeze"), "commands.tick.status.frozen")
			age := d.age()

			// OpenPlay acknowledges control packets without moving the actor.
			owner := compactSaveOpen(t, ctx, addr, 776, actor.name)
			checkRestoredRotationSync(t, owner, actor)
			first := restoredRotationPair{t: t, actorID: owner.EntityID, seed: actor, label: "already present"}
			first.wait(ctx, existing)
			want := [3]byte{245, 125, 125}
			if first.angles != want {
				t.Errorf("already present watcher Add Entity pitch/yaw/head = %v, want %v", first.angles, want)
			}
			d.expectAge(age)
			newcomer := compactSaveOpen(t, ctx, addr, 776, late.name)
			checkRestoredRotationSync(t, newcomer, late)
			replay := restoredRotationPair{t: t, actorID: owner.EntityID, seed: actor, label: "later join"}
			lateAge := observeRestoredRotationLate(t, ctx, newcomer, late, &replay, &d, age)
			if replay.angles != want {
				t.Errorf("later join watcher Add Entity pitch/yaw/head = %v, want %v", replay.angles, want)
			}
			t.Logf("restored actor yaw/pitch=%v, Add Entity pitch/yaw/head bytes early=%v late=%v, game time=%d→%d",
				actor.look, first.angles, replay.angles, age, lateAge)
		})
	}
}

func writeRestoredRotationSeed(t *testing.T, worldDir string, seed restoredRotationSeed) {
	t.Helper()
	uuid := server.OfflineUUID(seed.name)
	id := make([]int32, 4)
	for i := range id {
		id[i] = int32(binary.BigEndian.Uint32(uuid[4*i:]))
	}
	tag := map[string]any{
		"DataVersion":    int32(world.DataVersion26_2),
		"Dimension":      "minecraft:overworld",
		"UUID":           id,
		"Pos":            nbt.List{Elem: nbt.TagDouble, Items: []any{seed.pos[0], seed.pos[1], seed.pos[2]}},
		"Rotation":       nbt.List{Elem: nbt.TagFloat, Items: []any{seed.look[0], seed.look[1]}},
		"OnGround":       int8(1),
		"Health":         float32(20),
		"playerGameType": int32(server.GameModeSurvival),
	}
	var raw bytes.Buffer
	zw := gzip.NewWriter(&raw)
	if err := nbt.WriteNamed(zw, "", tag); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	playerDir := filepath.Join(worldDir, "players", "data")
	if err := os.MkdirAll(playerDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(playerDir, server.DashUUID(uuid)+".dat"), raw.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Logf("%s native source SHA-256 %x UUID=%x Pos=%v Rotation=%v", seed.name, sha256.Sum256(raw.Bytes()), uuid, seed.pos, seed.look)
}

func checkRestoredRotationSync(t *testing.T, c *conformance.PlayClient, seed restoredRotationSeed) {
	t.Helper()
	count := 0
	for _, p := range c.InitialPackets() {
		if p.ID != server.IDPlaySyncPos {
			continue
		}
		count++
		t.Logf("%s initial Sync Position raw=%x", seed.name, p.Data)
		checkAnchorSync(t, seed.name, p.Data, seed.pos, seed.look[0], seed.look[1])
	}
	if count != 1 {
		t.Fatalf("%s opening stream contained %d Sync Position packets, want one", seed.name, count)
	}
}

type restoredRotationChunk struct {
	seen, acknowledged bool
}

func (c *restoredRotationChunk) observe(t *testing.T, p conformance.Packet) {
	t.Helper()
	switch p.ID {
	case server.IDPlayChunkData:
		r := protocol.NewPacketReader(p.Data)
		x, xErr := r.Int()
		z, zErr := r.Int()
		if xErr != nil || zErr != nil {
			t.Fatalf("invalid Chunk Data coordinates: %v %v", xErr, zErr)
		}
		c.seen = c.seen || x == 0 && z == 0
	case server.IDPlayChunkBatchDone:
		if c.seen {
			r := protocol.NewPacketReader(p.Data)
			n, err := r.VarInt()
			if err != nil || n < 1 || r.Remaining() != 0 {
				t.Fatalf("invalid watched Chunk Batch Finished %x: %v", p.Data, err)
			}
			// PlayClient sent its acknowledgment before returning the packet.
			c.acknowledged = true
		}
	}
}

func waitRestoredRotationChunk(t *testing.T, ctx context.Context, c *conformance.PlayClient) {
	t.Helper()
	var chunk restoredRotationChunk
	for _, p := range c.InitialPackets() {
		chunk.observe(t, p)
	}
	if chunk.acknowledged {
		return
	}
	_, err := c.WaitPacket(ctx, func(p conformance.Packet) bool {
		chunk.observe(t, p)
		return chunk.acknowledged
	})
	if err != nil {
		t.Fatalf("watcher did not acknowledge a batch with chunk 0,0: %v", err)
	}
}

func observeRestoredRotationLate(t *testing.T, ctx context.Context, c *conformance.PlayClient, late restoredRotationSeed, pair *restoredRotationPair, driver *movingBorderDriver, age int64) int64 {
	t.Helper()
	var chunk restoredRotationChunk
	const movementReceipt = "restored-rotation-watcher-moved"
	var moved bool
	observe := func(p conformance.Packet) {
		chunk.observe(t, p)
		pair.observe(p)
		moved = moved || compactSaveLiteralToken(p, movementReceipt)
	}
	for _, p := range c.InitialPackets() {
		observe(p)
	}

	// Only the watcher moves. The exact new position makes acceptance
	// observable, while staying in the saved actor's chunk.
	x, y, z := late.pos[0]+0.25, late.pos[1], late.pos[2]
	move := func() {
		t.Helper()
		if err := c.Move(x, y, z, late.look[0], late.look[1], true); err != nil {
			t.Fatal(err)
		}
		cmd := fmt.Sprintf(`execute if entity @s[x=%g,y=%g,z=%g,distance=..0.001] run tellraw @s "%s"`, x, y, z, movementReceipt)
		if err := c.Command(cmd); err != nil {
			t.Fatal(err)
		}
	}
	fence := func() {
		t.Helper()
		ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		token := fmt.Sprintf("restored-rotation-late-%d", age)
		if err := compactSaveFence(ctx, c, token, observe); err != nil {
			t.Fatalf("waiting for late observer fence at game time %d: %v", age, err)
		}
	}
	move()
	fence()
	for _, count := range []int{2, 6, 16} {
		if moved && chunk.acknowledged && pair.seen {
			break
		}
		driver.step(age, count)
		age += int64(count)
		if !moved {
			move()
		}
		fence()
	}
	if !moved || !chunk.acknowledged || !pair.seen {
		t.Fatalf("late watcher after bounded game ticks: position=(%g,%g,%g) accepted=%t chunk=%t batch=%t actor pairing=%t",
			x, y, z, moved, chunk.seen, chunk.acknowledged, pair.seen)
	}
	driver.expectAge(age)
	t.Logf("late watcher accepted position (%g,%g,%g), acknowledged actor chunk and received actor pairing by game time %d", x, y, z, age)
	return age
}

type restoredRotationPair struct {
	t       *testing.T
	actorID int32
	seed    restoredRotationSeed
	label   string
	seen    bool
	angles  [3]byte
}

func (s *restoredRotationPair) wait(ctx context.Context, c *conformance.PlayClient) {
	s.t.Helper()
	for _, p := range c.InitialPackets() {
		s.observe(p)
	}
	if s.seen {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if _, err := c.WaitPacket(ctx, func(p conformance.Packet) bool {
		s.observe(p)
		return s.seen
	}); err != nil {
		s.t.Fatalf("%s: waiting for restored player Add Entity: %v", s.label, err)
	}
}

func (s *restoredRotationPair) observe(p conformance.Packet) {
	t := s.t
	t.Helper()
	if s.seen || p.ID != server.IDPlaySpawnEntity {
		return
	}
	r := protocol.NewPacketReader(p.Data)
	entity, idErr := r.VarInt()
	uuid, uuidErr := r.UUID()
	if idErr != nil || uuidErr != nil {
		t.Fatalf("%s: malformed Add Entity identity %x: %v %v", s.label, p.Data, idErr, uuidErr)
	}
	wantUUID := server.OfflineUUID(s.seed.name)
	if uuid != wantUUID && entity != s.actorID {
		return
	}
	kind, kindErr := r.VarInt()
	if kindErr != nil || kind != server.EntityTypePlayer || uuid != wantUUID || entity != s.actorID {
		t.Fatalf("%s: wrong Add Entity identity id=%d UUID=%x type=%d, packet=%x", s.label, entity, uuid, kind, p.Data)
	}
	var pos [3]float64
	for i := range pos {
		v, err := r.Double()
		if err != nil {
			t.Fatalf("%s: decode Add Entity position %x: %v", s.label, p.Data, err)
		}
		pos[i] = v
	}
	x, y, z, err := r.ReadLpVec3()
	if err != nil || math.IsNaN(x) || math.IsNaN(y) || math.IsNaN(z) || math.IsInf(x, 0) || math.IsInf(y, 0) || math.IsInf(z, 0) {
		t.Fatalf("%s: invalid Add Entity motion %x: %v", s.label, p.Data, err)
	}
	for i := range s.angles {
		v, err := r.Byte()
		if err != nil {
			t.Fatalf("%s: decode Add Entity rotation %x: %v", s.label, p.Data, err)
		}
		s.angles[i] = v
	}
	data, err := r.VarInt()
	if err != nil || r.Remaining() != 0 || data != 0 || pos != s.seed.pos {
		t.Fatalf("%s: invalid Add Entity position=%v want=%v data=%d packet=%x error=%v", s.label, pos, s.seed.pos, data, p.Data, err)
	}
	s.seen = true
	t.Logf("%s watcher Add Entity raw=%x id=%d Pos=%v motion=(%g,%g,%g) pitch/yaw/head=%v",
		s.label, p.Data, entity, pos, x, y, z, s.angles)
}
