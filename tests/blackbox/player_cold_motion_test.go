//go:build blackbox

package blackbox

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

const coldMotionObjective = "ColdMotionTime"

// TestPlayerColdMotionParity traces ordinary airborne admission from a saved
// upward Motion and an omitted field. Both start their live fall at zero.
func TestPlayerColdMotionParity(t *testing.T) {
	const watcherName, omittedName = "ColdMotionWatch", "ColdMotionZero"
	if os.Getenv(targetProp) != "" {
		t.Skip("cold player-file comparison needs in-process mc-go configuration")
	}
	jar := blackboxJar(t)
	for _, endpoint := range []string{"vanilla", "mc-go"} {
		t.Run(endpoint, func(t *testing.T) {
			port, ok := freePort()
			if !ok {
				t.Skip("loopback unavailable")
			}
			dir := t.TempDir()
			worldDir := filepath.Join(dir, "world")
			seeds := writeColdMotionSeeds(t, worldDir, omittedName)
			var addr string
			if endpoint == "vanilla" {
				addr, _ = startVanillaInDir(t, jar, port,
					map[string]string{"level-name": "world", "gamemode": "survival", "view-distance": "2", "simulation-distance": "2"},
					map[string]string{"ops.json": opsJSONFor(watcherName, stationaryPlayer, omittedName)}, dir)
			} else {
				addr = startMcGoCfg(t, port, func(s *server.Server) {
					s.WorldDir = worldDir
					s.GameMode = server.GameModeSurvival
					s.ViewDistance, s.SimulationDistance = 2, 2
					s.OpsRequired = true
					for _, name := range []string{watcherName, stationaryPlayer, omittedName} {
						s.SetOpLevel(name, 4)
					}
				})
			}
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
			defer cancel()
			other := compactSaveOpen(t, ctx, addr, 776, watcherName)
			defer other.Close()
			watcher := airborneFrameObserver{t: t, ctx: ctx, client: other}
			watcher.command("fill -3 161 -6 4 161 2 minecraft:stone", "commands.fill.success")
			watcher.command("execute if block 0 161 0 minecraft:stone if block 1 161 0 minecraft:stone", "commands.execute.conditional.pass")
			// Clear both player columns through the full gravity sweep.
			// The expected recurrence remains under four blocks per frame.
			for _, block := range []string{"stone", "air"} {
				command := "fill 0 166 0 1 172 0 minecraft:" + block
				args := watcher.command(command, "commands.fill.success")
				if len(args) != 1 || unwrapComponentArgument(args[0]) != int32(14) {
					t.Fatalf("%s changed %#v, want all 14 cells", command, args)
				}
			}
			watcher.command("tp @s 0.5 162 -4.5 0 0", "commands.teleport.success.location.single")
			watcher.command("tick freeze", "commands.tick.status.frozen")
			watcher.command("save-off", "commands.save.disabled")
			age := watcher.gameTime()
			watcher.command("scoreboard objectives add "+coldMotionObjective+" minecraft.custom:minecraft.play_time", "commands.scoreboard.objectives.add.success")
			watcher.command("scoreboard objectives setdisplay sidebar "+coldMotionObjective, "commands.scoreboard.objectives.display.set")

			for _, seed := range seeds {
				t.Run(seed.label, func(t *testing.T) {
					raw, err := os.ReadFile(seed.path)
					if err != nil || sha256.Sum256(raw) != seed.digest {
						t.Fatalf("source file changed before cold join: sha256=%x, path=%s, error=%v", sha256.Sum256(raw), seed.path, err)
					}
					actor := compactSaveOpen(t, ctx, addr, 776, seed.name)
					defer actor.Close()
					clock := coldMotionClock{holder: seed.name}
					syncs := 0
					for _, p := range actor.InitialPackets() {
						clock.score(t, p)
						if p.ID == server.IDPlaySyncPos {
							checkColdMotionSync(t, p.Data, seed.pos, clock)
							syncs++
						}
					}
					if syncs != 1 {
						t.Fatalf("cold Join had %d Sync Position packets, want one", syncs)
					}
					// OpenPlay sends transport acknowledgements and Player Loaded.
					// No client movement is sent before or during these reads.
					checkColdOwnerMotion(t, ctx, actor, seed, &clock, 1)
					checkColdMotionPair(t, ctx, other, actor.EntityID, seed)
					for i, next := range []int32{1, 1, 3} {
						waitColdMotionFrame(t, ctx, actor, &clock, clock.frame+next)
						checkColdOwnerMotion(t, ctx, actor, seed, &clock, int32(i)+2)
					}
					if got := watcher.gameTime(); got != age {
						t.Fatalf("world time changed during cold admission %d -> %d", age, got)
					}
				})
			}
		})
	}
}

type coldMotionSeed struct {
	label, name, path string
	uuid              [16]byte
	pos               [3]float64
	saved             bool
	digest            [sha256.Size]byte
}

func writeColdMotionSeeds(t *testing.T, worldDir, omittedName string) []coldMotionSeed {
	t.Helper()
	const unsupportedY = 170.42
	seeds := []coldMotionSeed{
		{label: "saved-upward-motion", name: stationaryPlayer, pos: [3]float64{.5, unsupportedY, .5}, saved: true},
		{label: "omitted-motion", name: omittedName, pos: [3]float64{1.5, unsupportedY, .5}},
	}
	playerDir := filepath.Join(worldDir, "players", "data")
	if err := os.MkdirAll(playerDir, 0o700); err != nil {
		t.Fatal(err)
	}
	for i := range seeds {
		seed := &seeds[i]
		seed.uuid = server.OfflineUUID(seed.name)
		root := map[string]any{
			"DataVersion":    int32(world.DataVersion26_2),
			"Dimension":      "minecraft:overworld",
			"UUID":           coldMotionUUIDNBT(seed.uuid),
			"Pos":            nbt.List{Elem: nbt.TagDouble, Items: []any{seed.pos[0], seed.pos[1], seed.pos[2]}},
			"Rotation":       nbt.List{Elem: nbt.TagFloat, Items: []any{float32(0), float32(0)}},
			"OnGround":       int8(0),
			"FallFlying":     int8(0),
			"Health":         float32(20),
			"playerGameType": int32(server.GameModeSurvival),
		}
		if seed.saved {
			// Bit-exact upward velocity from the measured native airborne save.
			root["Motion"] = nbt.List{Elem: nbt.TagDouble, Items: []any{0., math.Float64frombits(0x3fd5532610ebedf5), 0.}}
		}
		var raw bytes.Buffer
		zw := gzip.NewWriter(&raw)
		if err := nbt.WriteNamed(zw, "", root); err != nil {
			t.Fatal(err)
		}
		if err := zw.Close(); err != nil {
			t.Fatal(err)
		}
		seed.path = filepath.Join(playerDir, server.DashUUID(seed.uuid)+".dat")
		seed.digest = sha256.Sum256(raw.Bytes())
		if err := os.WriteFile(seed.path, raw.Bytes(), 0o600); err != nil {
			t.Fatal(err)
		}
		t.Logf("%s source SHA-256 %x UUID=%v Pos=%v Motion=%v", seed.label, seed.digest, root["UUID"], seed.pos, root["Motion"])
	}
	return seeds
}

func coldMotionUUIDNBT(uuid [16]byte) []int32 {
	parts := make([]int32, 4)
	for i := range parts {
		parts[i] = int32(binary.BigEndian.Uint32(uuid[4*i:]))
	}
	return parts
}

type coldMotionClock struct {
	holder string
	frame  int32
}

func (c *coldMotionClock) score(t *testing.T, p conformance.Packet) {
	t.Helper()
	if p.ID != server.IDPlayUpdateScore {
		return
	}
	r := protocol.NewPacketReader(p.Data)
	holder, a := r.String()
	objective, b := r.String()
	value, d := r.VarInt()
	if a != nil || b != nil || d != nil {
		t.Fatalf("invalid play_time score packet %x: %v %v %v", p.Data, a, b, d)
	}
	if holder != c.holder || objective != coldMotionObjective {
		return
	}
	if value != c.frame+1 {
		t.Fatalf("actor %s play_time jumped from %d to %d", c.holder, c.frame, value)
	}
	c.frame = value
}

func checkColdMotionSync(t *testing.T, raw []byte, want [3]float64, clock coldMotionClock) {
	t.Helper()
	r := protocol.NewPacketReader(raw)
	teleport, err := r.VarInt()
	if err != nil {
		t.Fatal(err)
	}
	pos, motion := coldMotionWireVec(t, r), coldMotionWireVec(t, r)
	yaw, a := r.Float()
	pitch, b := r.Float()
	flags, c := r.Int()
	if a != nil || b != nil || c != nil || r.Remaining() != 0 || flags != 0 || pos != want ||
		playerSaveMotionBits(motion) != [3]uint64{} || yaw != 0 || pitch != 0 || clock.frame != 0 {
		t.Fatalf("unexpected initial owner Sync Position %x: Pos=%v Motion=%v angles=(%g,%g) flags=%#x frame=%d, want absolute Pos=%v with zero motion before frame 1",
			raw, pos, motion, yaw, pitch, flags, clock.frame, want)
	}
	t.Logf("initial owner Sync Position %x id=%d Pos=%v Motion=%v before frame 1", raw, teleport, pos, motion)
}

func checkColdMotionPair(t *testing.T, ctx context.Context, other *conformance.PlayClient, id int32, seed coldMotionSeed) {
	t.Helper()
	clock := coldMotionClock{holder: seed.name}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	_, err := other.WaitPacket(ctx, func(p conformance.Packet) bool {
		clock.score(t, p)
		if p.ID != server.IDPlaySpawnEntity {
			return false
		}
		r := protocol.NewPacketReader(p.Data)
		eid, a := r.VarInt()
		uuid, b := r.UUID()
		if a != nil || b != nil {
			t.Fatalf("invalid observer Add Entity %x: %v %v", p.Data, a, b)
		}
		if eid != id {
			return false
		}
		kind, a := r.VarInt()
		if a != nil || uuid != seed.uuid || kind != server.EntityTypePlayer {
			t.Fatalf("observer paired an unexpected entity id=%d uuid=%v type=%d: %v", eid, uuid, kind, a)
		}
		pos := coldMotionWireVec(t, r)
		start := len(p.Data) - r.Remaining()
		x, y, z, err := r.ReadLpVec3()
		packed := p.Data[start : len(p.Data)-r.Remaining()]
		if err != nil || pos != seed.pos || x != 0 || y != 0 || z != 0 || !bytes.Equal(packed, []byte{0}) || clock.frame != 0 {
			t.Fatalf("unexpected initial observer Add Entity %x: Pos=%v Motion=(%g,%g,%g) packed=%x frame=%d error=%v, want Pos=%v with zero motion before frame 1",
				p.Data, pos, x, y, z, packed, clock.frame, err, seed.pos)
		}
		t.Logf("initial observer Add Entity %x id=%d Pos=%v Motion=(%g,%g,%g) before frame 1", p.Data, eid, pos, x, y, z)
		return true
	})
	if err != nil {
		t.Fatalf("waiting for cold observer pairing: %v", err)
	}
}

func checkColdOwnerMotion(t *testing.T, ctx context.Context, actor *conformance.PlayClient, seed coldMotionSeed, clock *coldMotionClock, tx int32) {
	t.Helper()
	var query protocol.Buffer
	query.VarInt(tx)
	query.VarInt(actor.EntityID)
	if err := actor.SendPacket(server.IDPlayEntityTagQuerySB, query.Bytes()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	_, err := actor.WaitPacket(ctx, func(p conformance.Packet) bool {
		clock.score(t, p)
		if p.ID != server.IDPlayTagQueryCB {
			return false
		}
		r := bytes.NewReader(p.Data)
		id, a := protocol.ReadVarInt(r)
		value, b := nbt.ReadUnnamed(r)
		tag, ok := value.(map[string]any)
		if a != nil || b != nil || id != tx || !ok || r.Len() != 0 {
			t.Fatalf("invalid owner Tag Query tx=%d want %d type=%T remaining=%d errors=%v %v", id, tx, value, r.Len(), a, b)
		}
		checkJumpProbePose(t, "cold owner", tag, seed.pos)
		if tag["OnGround"] != int8(0) || !reflect.DeepEqual(tag["UUID"], coldMotionUUIDNBT(seed.uuid)) ||
			tag["playerGameType"] != int32(server.GameModeSurvival) {
			t.Fatalf("invalid owner Tag Query identity or state UUID=%v OnGround=%v game mode=%v", tag["UUID"], tag["OnGround"], tag["playerGameType"])
		}
		motion := playerJumpNBTMotion(t, tag)
		var want [3]float64
		for frame := int32(0); frame < clock.frame; frame++ {
			want[1] = (want[1] - .08) * float64(float32(.98))
		}
		gotBits, wantBits := playerSaveMotionBits(motion), playerSaveMotionBits(want)
		t.Logf("owner Tag Query %d after play_time %d Pos=%v Motion=%v bits=%016x", tx, clock.frame, seed.pos, motion, gotBits)
		if gotBits != wantBits {
			t.Errorf("after play_time %d, Motion=%v bits=%016x, want %v bits=%016x", clock.frame, motion, gotBits, want, wantBits)
		}
		return true
	})
	if err != nil {
		t.Fatalf("waiting for cold owner Tag Query %d: %v", tx, err)
	}
}

func waitColdMotionFrame(t *testing.T, ctx context.Context, actor *conformance.PlayClient, clock *coldMotionClock, frame int32) {
	t.Helper()
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	if _, err := actor.WaitPacket(ctx, func(p conformance.Packet) bool {
		clock.score(t, p)
		return clock.frame >= frame
	}); err != nil {
		t.Fatalf("waiting for cold player score %d: %v", frame, err)
	}
}

func coldMotionWireVec(t *testing.T, r *protocol.PacketReader) [3]float64 {
	t.Helper()
	var vector [3]float64
	for i := range vector {
		x, err := r.Double()
		if err != nil || math.IsInf(x, 0) || math.IsNaN(x) {
			t.Fatalf("invalid wire vector component %g: %v", x, err)
		}
		vector[i] = x
	}
	return vector
}
