package blackbox

import (
	"bytes"
	"context"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestArrowPlayerHitGameEventWireParity(t *testing.T) {
	const shooterName, victimName = "ArrowEventOp", "ArrowEventVictim"
	targets := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor(shooterName)}, func(s *server.Server) {
		s.OpsRequired = true
		s.SetOpLevel(shooterName, 4)
	})
	defer targets.cleanup()
	isArrowEvent := func(p conformance.Packet) bool {
		return p.ID == server.IDPlayGameEvent && len(p.Data) > 0 && p.Data[0] == 6
	}
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			shooter := openChatTestPeer(t, target.addr, shooterName)
			victim := openChatTestPeer(t, target.addr, victimName)
			capturePlayCommand(t, shooter, "gamemode creative @s")
			capturePlayCommand(t, shooter, "gamemode survival "+victimName)
			capturePlayCommand(t, shooter, "item replace entity @s weapon.mainhand with minecraft:bow")
			if err := shooter.Command("tp @s 4.5 -60 2.5 0 0"); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			waitReconfigurationPosition(t, ctx, shooter, [3]float64{4.5, -60, 2.5}, 0, 0)
			if err := shooter.Command("tp " + victimName + " 4.5 -60 12.5 0 0"); err != nil {
				t.Fatal(err)
			}
			waitReconfigurationPosition(t, ctx, victim, [3]float64{4.5, -60, 12.5}, 0, 0)

			var use protocol.Buffer
			use.VarInt(0)
			use.VarInt(1)
			use.Float(0)
			use.Float(0)
			sendChatWirePacket(t, shooter, server.IDPlayUseItemSB, use.Bytes())
			time.Sleep(1500 * time.Millisecond)
			var release protocol.Buffer
			release.VarInt(5)
			release.Position(0, 0, 0)
			release.Byte(0)
			release.VarInt(2)
			sendChatWirePacket(t, shooter, server.IDPlayPlayerActionSB, release.Bytes())

			var victimEvents [][]byte
			if _, err := victim.WaitPacket(ctx, func(p conformance.Packet) bool {
				if isArrowEvent(p) {
					victimEvents = append(victimEvents, p.Data)
				}
				if p.ID != server.IDPlaySetHealth {
					return false
				}
				hp, err := protocol.NewPacketReader(p.Data).Float()
				return err == nil && hp < 20
			}); err != nil {
				t.Fatalf("victim received no damage after the shot: %v", err)
			}
			for _, p := range capturePlayCommand(t, victim, "help list", server.IDPlayGameEvent) {
				if isArrowEvent(p) {
					victimEvents = append(victimEvents, p.Data)
				}
			}
			if len(victimEvents) != 0 {
				t.Errorf("arrow-hit event reached the victim: %x", victimEvents)
			}

			eventCtx, stop := context.WithTimeout(t.Context(), 5*time.Second)
			defer stop()
			p, err := shooter.WaitPacket(eventCtx, isArrowEvent)
			if err != nil || !bytes.Equal(p.Data, []byte{6, 0, 0, 0, 0}) {
				t.Fatalf("shooter Game Event: %#x %x, error %v", p.ID, p.Data, err)
			}
			for _, p := range capturePlayCommand(t, shooter, "help list", server.IDPlayGameEvent) {
				if isArrowEvent(p) {
					t.Errorf("shooter received a second arrow-hit event: %x", p.Data)
				}
			}
		})
	}
}
