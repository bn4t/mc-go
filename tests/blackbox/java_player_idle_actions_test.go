//go:build blackbox

package blackbox

import (
	"context"
	"testing"
	"time"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// Send one action per connection. The 74 s checkpoint is after the idle
// timeout for transport controls and before it for a single reset at 28 s.
func TestJavaPlayerIdleActionsParity(t *testing.T) {
	runJavaIdleProbeLimit(t, 24, func(t *testing.T, addr, path string) {
		if value := idleProbeProperty(t, path); value != "1" {
			t.Fatalf("idle timeout=%q", value)
		}
		ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
		defer cancel()
		op := idleProbeOpen(t, ctx, addr, idleOperator)
		var dig, attack, interact, sign, useOn, farUse, invalidUse protocol.Buffer
		dig.VarInt(4)
		dig.Position(0, 0, 0)
		dig.Byte(0)
		dig.VarInt(1)
		attack.VarInt(2147483647)
		interact.VarInt(2147483647)
		interact.VarInt(0)
		interact.Byte(0)
		interact.Bool(false)
		sign.Position(3, -60, 3)
		sign.Bool(true)
		for range 4 {
			sign.String("")
		}
		hit := func(body *protocol.Buffer, x int32, cursorX float32) {
			body.VarInt(0)
			body.Position(x, -61, 3)
			body.VarInt(1)
			body.Float(cursorX)
			body.Float(1)
			body.Float(.5)
			body.Bool(false)
			body.Bool(false)
			body.VarInt(1)
		}
		hit(&useOn, 3, .5)
		hit(&farUse, 300, .5)
		hit(&invalidUse, 3, 2)
		cases := []struct {
			name   string
			id     int32
			data   []byte
			active bool
		}{
			{"IdleInput", server.IDPlayPlayerInputSB, []byte{0}, true},
			{"IdleHigh", server.IDPlayPlayerInputSB, []byte{128}, true},
			{"IdleSprint", server.IDPlayPlayerCommandSB, []byte{0, 1, 0}, true},
			{"IdleSwing", server.IDPlaySwingArmSB, []byte{0}, true},
			{"IdleAttack", server.IDPlayAttackSB, attack.Bytes(), true},
			{"IdleInteract", server.IDPlayInteractSB, interact.Bytes(), true},
			{"IdleAction", server.IDPlayPlayerActionSB, dig.Bytes(), true},
			{"IdleUse", server.IDPlayUseItemSB, make([]byte, 10), true},
			{"IdleNear", server.IDPlayUseItemOnSB, useOn.Bytes(), true},
			{"IdleFar", server.IDPlayUseItemOnSB, farUse.Bytes(), false},
			{"IdleStats", server.IDPlayClientStatusSB, []byte{1}, true},
			{"IdleClick", server.IDPlayClickContainerSB, []byte{9, 0, 0, 0, 0, 0, 0, 0}, true},
			{"IdleButton", server.IDPlayContainerButtonClickSB, []byte{9, 1}, true},
			{"IdleRecipe", server.IDPlayPlaceRecipeSB, []byte{9, 0, 0}, true},
			{"IdleSign", server.IDPlayUpdateSignSB, sign.Bytes(), true},
			{"IdleCamera", server.IDPlaySpectatorActionSB, []byte{0}, true},
			{"IdleSurvival", server.IDPlaySpectatorActionSB, []byte{0}, false},
			{"IdleBundle", server.IDPlayBundleItemSelectedSB, []byte{1, 1}, false},
			{"IdlePong", 0, nil, false},
			{"IdleBadHit", server.IDPlayUseItemOnSB, invalidUse.Bytes(), false},
			{"IdleWatch", server.IDPlayAttackSB, attack.Bytes(), false},
			{"IdleSameSlot", server.IDPlayHeldChangeSB, []byte{0, 0}, true},
			{"IdleBadSlot", server.IDPlayHeldChangeSB, []byte{0, 9}, false},
		}
		peers := make([]*idleProbePeer, len(cases))
		for i, tc := range cases {
			peers[i] = idleProbeOpen(t, ctx, addr, tc.name)
		}
		idleProbeCommand(t, op, "gamemode spectator IdleCamera", "commands.gamemode.success.other")
		idleProbeCommand(t, op, "tp IdleNear 3.5 -60 3.5", "commands.teleport.success.location.single")
		idleProbeCommand(t, op, "gamemode spectator IdleWatch", "commands.gamemode.success.other")
		idleProbeCommand(t, op, "tp IdleBadHit 3.5 -60 3.5", "commands.teleport.success.location.single")
		if slot := idleActivitySlot(t, op, "IdleSameSlot"); slot != 0 {
			t.Fatalf("initial slot %d", slot)
		}
		checkpoint := time.NewTimer(74 * time.Second)
		defer checkpoint.Stop()
		<-time.After(28 * time.Second)
		for i, tc := range cases {
			if tc.id != 0 {
				mixedSend(t, peers[i].client, tc.id, tc.data)
			}
		}
		for i, p := range peers {
			p.ping(t, int64(7170+i))
			if p.pongs != 1 {
				t.Errorf("%s missing first Pong", p.client.Username())
			}
		}
		<-checkpoint.C
		for i, tc := range cases {
			peer := peers[i]
			if tc.active {
				peer.ping(t, int64(8360+i))
				if peer.pongs != 2 {
					t.Errorf("%s missing second Pong", tc.name)
				}
			}
			checkIdleProbePeer(t, peer, "one packet", tc.active)
		}
	})
}
