//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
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

// Each saved player joins already gliding. With the world frozen and no
// movement claims, every sweep starts at that player's saved location.
// Keep the displayed play_time in the trace to distinguish damage before
// the clock update from health, hunger and equipment after it.
func TestGlideImpactParity(t *testing.T) {
	jar := blackboxJar(t)
	const loader = "GlideWatch"
	rows := []struct {
		name    string
		gravity float64
		yaw     float32
		wall    int
		offset  float64
		want    []string
	}{
		{"ImpactOpen", 0.2, -90, 13, 0.2, []string{"20:wear1", "40:wear2"}},
		{"ImpactNow", 0.2, -90, 11, 0.2, []string{"20:wear1", "40:wear2"}},
		{"ImpactTen", 0.2, -90, 11, 0.301, []string{"20:wear1", "40:wear2"}},
		{"ImpactTwenty", 0.2, -90, 11, 0.5, []string{"20:wear1", "21:16", "22:H18.092299/20/5", "31:H18.925632/20/5", "36:16", "37:H17.105793/20/4", "40:wear2", "41:H17.772459/20/4"}},
		{"ImpactLate", 0.2, -90, 11, 0.7, []string{"20:wear1", "27:16", "28:H16.274021/20/5", "37:H17.107355/20/5", "40:wear2"}},
		{"ImpactNormal", 0.08, -90, 11, 0.4, []string{"20:wear1", "38:16", "39:H19.049675/20/5", "40:wear2"}},
		{"ImpactLow", 0.08, -90, 11, 0.25, []string{"20:wear1", "40:wear2"}},
		{"ImpactAngle", 0.2, -77, 11, 0.7, []string{"20:wear1", "28:16", "29:H17.622438/20/5", "38:H18.455772/20/5", "40:wear2"}},
		{"ImpactHard", 0.5, -90, 11, 1.5, []string{"20:wear1", "24:16", "25:H8.448618/20/5", "34:H9.281951/20/5", "40:wear2", "42:16", "43:H0/20/4", "43:empty"}},
	}
	position := func(i int) [3]float64 { return [3]float64{10.7 - rows[i].offset, 170.5, 8.5 + float64(i)*7} }
	seed := filepath.Join(t.TempDir(), "world")
	names := []string{loader}
	for i, row := range rows {
		names = append(names, row.name)
		pos := position(i)
		saved := map[string]any{
			"DataVersion":    int32(world.DataVersion26_2),
			"Dimension":      "minecraft:overworld",
			"UUID":           coldMotionUUIDNBT(server.OfflineUUID(row.name)),
			"Pos":            nbt.List{Elem: nbt.TagDouble, Items: []any{pos[0], pos[1], pos[2]}},
			"Rotation":       nbt.List{Elem: nbt.TagFloat, Items: []any{row.yaw, float32(0)}},
			"Health":         float32(20),
			"playerGameType": int32(server.GameModeSurvival),
		}

		saved["FallFlying"] = int8(1)
		saved["equipment"] = map[string]any{"chest": map[string]any{"id": "minecraft:elytra", "count": int32(1)}}
		if row.gravity != .08 {
			saved["attributes"] = nbt.List{Elem: nbt.TagCompound, Items: []any{map[string]any{"id": "minecraft:gravity", "base": row.gravity}}}
		}
		writeColdNativePlayer(t, seed, row.name, saved)
	}
	for _, target := range []struct {
		name    string
		vanilla bool
	}{
		{"vanilla", true},
		{"mc-go", false},
	} {
		t.Run(target.name, func(t *testing.T) {
			worldDir := filepath.Join(t.TempDir(), "world")
			cpWorld(t, seed, worldDir)
			var addr string
			if target.vanilla {
				address, stop := startVanillaInDir(t, jar, expiryPort(t), map[string]string{
					"view-distance": "2", "simulation-distance": "2", "generate-structures": "false",
				}, map[string]string{"ops.json": opsJSONFor(names...)}, filepath.Dir(worldDir))
				defer stop()
				addr = address
			} else {
				s, address, stop := nativeSavePublicServer(t, worldDir)
				defer stop()
				for _, name := range names {
					s.SetOpLevel(name, 4)
				}
				addr = address
			}
			ctx, cancel := context.WithTimeout(t.Context(), 135*time.Second)
			defer cancel()
			watch := compactSaveOpen(t, ctx, addr, 776, loader)
			defer watch.Close()
			d := &movingBorderDriver{t: t, ctx: ctx, client: watch}

			movingBorderReply(t, d.command("tick freeze"), "commands.tick.status.frozen")
			age := d.age()
			movingBorderReply(t, d.command("scoreboard objectives add "+coldMotionObjective+" minecraft.custom:minecraft.play_time"), "commands.scoreboard.objectives.add.success")
			movingBorderReply(t, d.command("scoreboard objectives setdisplay sidebar "+coldMotionObjective), "commands.scoreboard.objectives.display.set")

			d.command("tp @s 32.5 171 36.5 0 0")
			for i, row := range rows {
				pos := position(i)
				z := int(pos[2])

				movingBorderReply(t, d.command(fmt.Sprintf("tp @s %d 176 %d", row.wall-3, z)), "commands.teleport.success.location.single")
				movingBorderReply(t, d.command(fmt.Sprintf("fill %d 130 %d %d 180 %d stone", row.wall, z-2, row.wall, z+3)), "commands.fill.success")

				actor := compactSaveOpen(t, ctx, addr, 776, row.name)
				clock := coldMotionClock{holder: row.name}
				var events []string
				check := func(q conformance.Packet) {
					clock.score(t, q)
					r := protocol.NewPacketReader(q.Data)
					switch q.ID {
					case server.IDPlaySetHealth:
						hp, a := r.Float()
						food, b := r.VarInt()
						sat, c := r.Float()
						if a != nil || b != nil || c != nil || r.Remaining() != 0 {
							t.Fatalf("%s health %x", row.name, q.Data)
						}
						events = append(events, fmt.Sprintf("%d:H%g/%d/%g", clock.frame, hp, food, sat))
					case server.IDPlayContainerSlot:
						v := fmt.Sprintf("%x", q.Data)
						switch v {
						case "0002000601fa0601000301":
							v = "wear1"
						case "0003000601fa0601000302":
							v = "wear2"
						case "0004000600":
							v = "empty"
						}
						events = append(events, fmt.Sprintf("%d:%s", clock.frame, v))
					case server.IDPlayDamageEvent:
						eid, a := r.VarInt()
						body, b := r.Read(r.Remaining())
						if a != nil || b != nil || eid != actor.EntityID || !slices.Equal(body, []byte{16, 0, 0, 0}) {
							t.Fatalf("%s unexpected damage event at %d for %d, want actor %d, type 16 without source, got %x", row.name, clock.frame, eid, actor.EntityID, q.Data)
						}
						events = append(events, fmt.Sprintf("%d:16", clock.frame))
					}
				}
				for _, q := range actor.InitialPackets() {
					check(q)
				}
				for clock.frame < 44 {
					q, err := actor.ReadPacket(ctx)
					if err != nil {
						t.Fatal(err)
					}
					check(q)
				}
				actor.Close()
				// First health can still precede the initial score on Go.
				if len(events) == 0 || events[0] != "1:H20/20/5" && events[0] != "0:H20/20/5" || !slices.Equal(events[1:], row.want) {
					t.Errorf("%s got %v, want initial health then %v", row.name, events, row.want)
				}
			}
			d.expectAge(age)
		})
	}
}
