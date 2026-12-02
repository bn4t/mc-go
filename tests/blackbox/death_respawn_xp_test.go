//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

type deathXPSync struct {
	progress     float32
	level, total int32
}

func decodeDeathXPSync(t *testing.T, p conformance.Packet) deathXPSync {
	t.Helper()
	r := protocol.NewPacketReader(p.Data)
	progress, progressErr := r.Float()
	level, levelErr := r.VarInt()
	total, totalErr := r.VarInt()
	if progressErr != nil || levelErr != nil || totalErr != nil || r.Remaining() != 0 {
		t.Fatalf("malformed Set Experience %x", p.Data)
	}
	return deathXPSync{progress, level, total}
}

// TestDeathRespawnExperienceParity pins the initial XP record and the points
// left at the death site under both settings of keep_inventory.
func TestDeathRespawnExperienceParity(t *testing.T) {
	withEffectiveSpawnServers(t, func(t *testing.T, addr, _ string, _ func() error) {
		ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
		defer cancel()
		victim := compactSaveOpen(t, ctx, addr, 776, effectiveDriverName)
		observer := compactSaveOpen(t, ctx, addr, 776, effectiveSpyName)
		d := movingBorderDriver{t: t, ctx: ctx, client: victim}
		movingBorderReply(t, d.command("gamerule minecraft:mob_drops false"), "commands.gamerule.set")
		movingBorderReply(t, d.command("tick freeze"), "commands.tick.status.frozen")
		for _, row := range []struct {
			name string
			keep bool
			x    float64
		}{
			{"drop", false, 8.5},
			{"keep", true, 40.5},
		} {
			t.Run(row.name, func(t *testing.T) {
				move := func(c *conformance.PlayClient, z float64) {
					t.Helper()
					if err := c.Command(fmt.Sprintf("tp @s %g -60 %g", row.x, z)); err != nil {
						t.Fatal(err)
					}
					mixedWait(t, c, func(p conformance.Packet) bool {
						if p.ID != server.IDPlaySyncPos {
							return false
						}
						x, y, gotZ, ok := parseSyncPos(p.Data)
						return ok && x == row.x && y == -60 && gotZ == z
					})
				}
				move(observer, 12.5)
				move(victim, 8.5)
				movingBorderReply(t, d.command(fmt.Sprintf("gamerule minecraft:keep_inventory %t", row.keep)), "commands.gamerule.set")
				if got := deathOrbPoints(t, ctx, observer, "xp-before-"+row.name); got != 0 {
					t.Fatalf("death site contained %d XP before the kill", got)
				}
				if err := victim.Command("experience add @s 19 points"); err != nil {
					t.Fatal(err)
				}
				initial := mixedWait(t, victim, func(p conformance.Packet) bool {
					return p.ID == server.IDPlaySetExperience && decodeDeathXPSync(t, p).total > 0
				})
				before := decodeDeathXPSync(t, initial)
				if want := (deathXPSync{progress: 0.27272722, level: 2, total: 19}); before != want {
					t.Fatalf("pre-death XP = %+v, want %+v", before, want)
				}
				if err := victim.Command("kill @s"); err != nil {
					t.Fatal(err)
				}
				mixedWait(t, victim, func(p conformance.Packet) bool { return p.ID == server.IDPlayCombatDeath })
				var wantXP deathXPSync
				wantDrop := 14
				if row.keep {
					wantXP, wantDrop = before, 0
				}
				if got := deathOrbPoints(t, ctx, observer, "xp-after-"+row.name); got != wantDrop {
					t.Errorf("death site XP = %d, want %d", got, wantDrop)
				}
				mixedSend(t, victim, server.IDPlayClientStatusSB, []byte{0})
				mixedWait(t, victim, func(p conformance.Packet) bool { return p.ID == server.IDPlayRespawn })
				mixedWait(t, victim, func(p conformance.Packet) bool { return p.ID == server.IDPlayDefaultSpawn })
				mixedSend(t, victim, server.IDPlayPlayerLoadedSB, nil)
				p := mixedWait(t, victim, func(p conformance.Packet) bool {
					return p.ID == server.IDPlaySetExperience || p.ID == server.IDPlaySetHealth
				})
				if p.ID != server.IDPlaySetExperience {
					t.Fatalf("received packet %#x before the first post-respawn Set Experience", p.ID)
				}
				if got := decodeDeathXPSync(t, p); got != wantXP {
					t.Errorf("respawn XP = %+v, want %+v", got, wantXP)
				}
				mixedWait(t, victim, func(p conformance.Packet) bool {
					if p.ID != server.IDPlaySetHealth {
						return false
					}
					health, err := protocol.NewPacketReader(p.Data).Float()
					return err == nil && health == 20
				})
				t.Logf("death site XP %d, first respawn Set Experience %+v", wantDrop, wantXP)
			})
			if t.Failed() {
				return
			}
		}
	})
}

func deathOrbPoints(t *testing.T, ctx context.Context, observer *conformance.PlayClient, fence string) int {
	t.Helper()
	if err := observer.Command("execute as @e[type=minecraft:experience_orb,distance=..6] run data get entity @s"); err != nil {
		t.Fatal(err)
	}
	var total int
	if err := compactSaveFence(ctx, observer, fence, func(p conformance.Packet) {
		if p.ID != server.IDPlaySystemChatCB {
			return
		}
		line := fmt.Sprintf("%#x:%s", p.ID, p.Data)
		if key, _, ok := componentArgs(line); !ok || key != "commands.data.entity.query" {
			return
		}
		data, parsed := parseSNBT(line)
		orb, compound := data.(map[string]any)
		value, valueOK := hrNum(orb["Value"])
		count, countOK := hrNum(orb["Count"])
		if !parsed || !compound || !valueOK || !countOK || value <= 0 || count <= 0 {
			t.Fatalf("invalid death orb data: %#v", data)
		}
		total += int(value) * int(count)
	}); err != nil {
		t.Fatal(err)
	}
	return total
}
