package blackbox

import (
	"context"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestDefaultDeathRespawnDimensionParity(t *testing.T) {
	const name = "DefaultRespawn"
	props := map[string]string{"gamemode": "adventure", "view-distance": "2", "simulation-distance": "2"}
	tg := requireBlackboxFiles(t, props, map[string]string{"ops.json": opsJSONFor(name)}, func(s *server.Server) {
		s.GameMode = server.GameModeAdventure
		s.ViewDistance, s.SimulationDistance = 2, 2
	})
	defer tg.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			c := compactSaveOpen(t, ctx, target.addr, 776, name)
			defer c.Close()
			mixedBarrier(t, c, "execute in minecraft:the_nether run forceload add 12 -9")
			mixedBarrier(t, c, "execute in minecraft:the_nether run setblock 12 200 -9 minecraft:stone")
			if err := c.Command(`execute in minecraft:the_nether if block 12 200 -9 minecraft:stone run tellraw @s "respawn floor present"`); err != nil {
				t.Fatal(err)
			}
			mixedWait(t, c, func(p conformance.Packet) bool {
				return compactSaveLiteralToken(p, "respawn floor present")
			})
			if err := c.Command("execute in minecraft:the_nether run setworldspawn 12 203 -9 -137.5 23.25"); err != nil {
				t.Fatal(err)
			}
			spawn := mixedWait(t, c, func(p conformance.Packet) bool { return p.ID == server.IDPlayDefaultSpawn })
			checkDeathRespawnDefaultSpawn(t, spawn.Data)
			t.Run("cross dimension", func(t *testing.T) {
				checkDefaultDeathRespawn(t, c)
				if err := c.Command(`execute if entity @s[advancements={minecraft:story/enter_the_nether=false}] run tellraw @s "travel advancement absent"`); err != nil {
					t.Fatal(err)
				}
				mixedWait(t, c, func(p conformance.Packet) bool { return compactSaveLiteralToken(p, "travel advancement absent") })
			})
			if t.Failed() {
				return
			}
			t.Run("same dimension", func(t *testing.T) { checkDefaultDeathRespawn(t, c) })
		})
	}
}

func checkDefaultDeathRespawn(t *testing.T, c *conformance.PlayClient) {
	t.Helper()
	if err := c.Command("kill @s"); err != nil {
		t.Fatal(err)
	}
	mixedWait(t, c, func(p conformance.Packet) bool { return p.ID == server.IDPlayCombatDeath })
	mixedSend(t, c, server.IDPlayClientStatusSB, []byte{0})
	next := func(id int32) conformance.Packet {
		t.Helper()
		packet := mixedWait(t, c, func(p conformance.Packet) bool {
			return p.ID == server.IDPlayRespawn || p.ID == server.IDPlaySyncPos || p.ID == server.IDPlayDefaultSpawn
		})
		if packet.ID != id {
			t.Fatalf("respawn sequence received %#x, want %#x", packet.ID, id)
		}
		return packet
	}
	respawn := decodeRespawnBlackbox(t, "default death", next(server.IDPlayRespawn).Data)
	if respawn.dim != "minecraft:the_nether" || respawn.dimType != 3 || !respawn.deathLoc || respawn.cooldown != 0 || respawn.dataKept != 0 {
		t.Fatalf("death respawn fields = %+v, want Nether, death location, zero cooldown and zero data-kept flags", respawn)
	}
	r := protocol.NewPacketReader(next(server.IDPlaySyncPos).Data)
	if _, err := r.VarInt(); err != nil {
		t.Fatal(err)
	}
	for i, want := range []float64{12.5, 201, -8.5, 0, 0, 0} {
		if got, err := r.Double(); err != nil || got != want {
			t.Fatalf("respawn sync coordinate %d = %v, error %v, want %v", i, got, err, want)
		}
	}
	yaw, yawErr := r.Float()
	pitch, pitchErr := r.Float()
	flags, flagsErr := r.Int()
	if yawErr != nil || pitchErr != nil || flagsErr != nil || yaw != -137.5 || pitch != 23.25 || flags != 0 || r.Remaining() != 0 {
		t.Fatalf("respawn sync yaw=%v pitch=%v flags=%#x trailing=%d errors=%v/%v/%v", yaw, pitch, flags, r.Remaining(), yawErr, pitchErr, flagsErr)
	}
	checkDeathRespawnDefaultSpawn(t, next(server.IDPlayDefaultSpawn).Data)
	mixedSend(t, c, server.IDPlayPlayerLoadedSB, nil)
	mixedWait(t, c, func(p conformance.Packet) bool {
		if p.ID != server.IDPlaySetHealth {
			return false
		}
		h, err := protocol.NewPacketReader(p.Data).Float()
		return err == nil && h == 20
	})
}

func checkDeathRespawnDefaultSpawn(t *testing.T, data []byte) {
	t.Helper()
	r := protocol.NewPacketReader(data)
	dim, dimErr := r.String()
	x, y, z, posErr := r.Position()
	yaw, yawErr := r.Float()
	pitch, pitchErr := r.Float()
	if dimErr != nil || posErr != nil || yawErr != nil || pitchErr != nil || dim != "minecraft:the_nether" ||
		x != 12 || y != 203 || z != -9 || yaw != -137.5 || pitch != 23.25 || r.Remaining() != 0 {
		t.Fatalf("unexpected default spawn record %x", data)
	}
}
