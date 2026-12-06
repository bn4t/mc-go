package blackbox

import (
	"context"
	"math"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestCombatLifecycleWireParity(t *testing.T) {
	const victimName, attackerName = "CombatVictim", "CombatSource"
	targets := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor(victimName, attackerName)}, nil)
	defer targets.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			victim := openChatTestPeer(t, target.addr, victimName)
			attacker := openChatTestPeer(t, target.addr, attackerName)
			capturePlayCommand(t, victim, "gamemode survival")
			capturePlayCommand(t, victim, "tp @s 0.5 -60 0.5 45 0", server.IDPlaySyncPos)
			capturePlayCommand(t, attacker, "tp @s 2.5 -60 0.5 90 0", server.IDPlaySyncPos)
			for _, peer := range []*conformance.PlayClient{victim, attacker} {
				sendChatWirePacket(t, peer, server.IDPlayPlayerLoadedSB, nil)
				assertPlayControlOutcome(t, peer, "")
			}

			if err := attacker.Move(2.5, -60, 0.5, 90, 0, true); err != nil {
				t.Fatal(err)
			}
			if err := victim.Move(0.5, -60, 0.5, 45, 0, true); err != nil {
				t.Fatal(err)
			}
			sendChatWirePacket(t, victim, server.IDPlayPlayerInputSB, []byte{0x20})
			trackingCtx, stopTracking := context.WithTimeout(t.Context(), 8*time.Second)
			defer stopTracking()
			if _, err := attacker.WaitPacket(trackingCtx, func(p conformance.Packet) bool {
				if p.ID != server.IDPlayEntityMetadata {
					return false
				}
				r := protocol.NewPacketReader(p.Data)
				id, idErr := r.VarInt()
				index, indexErr := r.Byte()
				typ, typErr := r.VarInt()
				flags, flagErr := r.Byte()
				return idErr == nil && indexErr == nil && typErr == nil && flagErr == nil &&
					id == victim.EntityID && index == 0 && typ == 0 && flags&0x02 != 0
			}); err != nil {
				t.Fatalf("attacker never received the victim's sneak flag: %v", err)
			}

			var entries, animations int
			for _, p := range capturePlayCommand(t, victim, "damage @s 1 minecraft:player_attack by "+attackerName, server.IDPlayEnterCombat, server.IDPlayHurtAnimation) {
				switch p.ID {
				case server.IDPlayEnterCombat:
					entries++
					if len(p.Data) != 0 {
						t.Fatalf("Combat Enter body = %x", p.Data)
					}
				case server.IDPlayHurtAnimation:
					animations++
					r := protocol.NewPacketReader(p.Data)
					id, idErr := r.VarInt()
					yaw, yawErr := r.Float()
					if idErr != nil || yawErr != nil || r.Remaining() != 0 || id != victim.EntityID || !(math.Abs(float64(yaw+45)) < 0.001) {
						t.Fatalf("Hurt Animation body = %x (entity %d, yaw %g, errors %v/%v)", p.Data, id, yaw, idErr, yawErr)
					}
				}
			}
			if entries != 1 || animations != 1 {
				t.Errorf("victim received %d Combat Enter and %d Hurt Animation packets", entries, animations)
			}
			observeCtx, stopObserving := context.WithTimeout(t.Context(), 8*time.Second)
			defer stopObserving()
			checkAttacker := func(p conformance.Packet) {
				if p.ID == server.IDPlayEnterCombat || p.ID == server.IDPlayHurtAnimation {
					t.Errorf("attacker received victim packet %#x (%x)", p.ID, p.Data)
				}
			}
			for {
				p, err := attacker.WaitPacket(observeCtx, func(p conformance.Packet) bool {
					return p.ID == server.IDPlayEnterCombat || p.ID == server.IDPlayHurtAnimation || p.ID == server.IDPlayDamageEvent
				})
				if err != nil {
					t.Fatalf("attacker never received the victim's Damage Event: %v", err)
				}
				checkAttacker(p)
				if p.ID == server.IDPlayDamageEvent {
					if id, err := protocol.NewPacketReader(p.Data).VarInt(); err == nil && id == victim.EntityID {
						break
					}
				}
			}
			for _, p := range capturePlayCommand(t, attacker, "time query gametime", server.IDPlayEnterCombat, server.IDPlayHurtAnimation) {
				checkAttacker(p)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
			defer cancel()
			p, err := victim.WaitPacket(ctx, func(p conformance.Packet) bool { return p.ID == server.IDPlayEndCombat })
			if err != nil {
				t.Fatalf("victim waiting for Combat End: %v", err)
			}
			r := protocol.NewPacketReader(p.Data)
			duration, err := r.VarInt()
			if err != nil || r.Remaining() != 0 || duration <= 300 || duration > 320 {
				t.Fatalf("Combat End body = %x (duration %d, error %v)", p.Data, duration, err)
			}
			for _, p := range capturePlayCommand(t, attacker, "time query gametime", server.IDPlayEndCombat) {
				if p.ID == server.IDPlayEndCombat {
					t.Errorf("attacker received Combat End body %x", p.Data)
				}
			}
			var deathOrder []int32
			for _, p := range capturePlayCommand(t, victim, "damage @s 20 minecraft:player_attack by "+attackerName,
				server.IDPlayEnterCombat, server.IDPlayCombatDeath, server.IDPlayEndCombat) {
				if p.ID == server.IDPlaySystemChatCB {
					continue
				}
				deathOrder = append(deathOrder, p.ID)
				if p.ID == server.IDPlayEndCombat && !slices.Equal(p.Data, []byte{0}) {
					t.Errorf("Combat End on the entry tick has body %x, want 00", p.Data)
				}
			}
			if want := []int32{server.IDPlayEnterCombat, server.IDPlayCombatDeath, server.IDPlayEndCombat}; !slices.Equal(deathOrder, want) {
				t.Errorf("lethal damage combat packet order = %x, want %x", deathOrder, want)
			}
		})
	}
}
