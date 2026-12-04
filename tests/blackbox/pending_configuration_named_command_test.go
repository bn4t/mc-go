//go:build blackbox

package blackbox

import (
	"bytes"
	"context"
	"fmt"
	"reflect"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

// TestPendingConfigurationNamedCommandParity checks that a target becomes
// visible to gameplay commands after initial Play admission.
func TestPendingConfigurationNamedCommandParity(t *testing.T) {
	const opName, player = "PendingGiveOp", "PendingGive"
	targets := requireBlackboxFiles(t,
		map[string]string{"view-distance": "2", "simulation-distance": "2"},
		map[string]string{"ops.json": opsJSONFor(opName, player)},
		func(s *server.Server) {
			s.ViewDistance, s.SimulationDistance = 2, 2
			s.OpsRequired = true
			s.SetOpLevel(opName, 4)
			s.SetOpLevel(player, 4)
		})
	defer targets.cleanup()
	diamond, ok := world.ItemID("diamond")
	if !ok {
		t.Fatal("missing diamond ID")
	}
	for _, endpoint := range []struct{ name, addr string }{
		{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo},
	} {
		t.Run(endpoint.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
			defer cancel()
			op := compactSaveOpen(t, ctx, endpoint.addr, 776, opName)
			defer op.Close()
			noteUseFence(t, ctx, op, "pending-name-operator-ready", nil)
			d := movingBorderDriver{t: t, ctx: ctx, client: op}

			actor := withholdInitialConfigurationFinish(t, endpoint.addr, player)
			defer actor.conn.Close()
			// The Configuration helper validates this UUID in Login Success.
			identity := server.DashUUID(offlineUUIDBlackbox(player))
			earlyGive := pendingNameCommandReplies(t, &d, "give "+player+" minecraft:diamond 7", "argument.entity.notfound.player")
			earlyTeleport := pendingNameCommandReplies(t, &d, "tp "+player+" 12.25 162 9.75", "argument.entity.notfound.entity")
			earlyUUID := pendingNameCommandReplies(t, &d, "tp "+identity+" 13.25 163 10.75", "argument.entity.notfound.entity")
			// Keep Finish unacknowledged through the authoritative command
			// fences. The actor reader has consumed only through Finish.
			probe := pendingNameProbe{t: t, actor: actor, diamond: diamond}
			probe.release()
			before := probe.liveDiamonds(411)
			t.Logf("held give=%v, held name tp=%v, held UUID tp=%v, pre-Join packet IDs=%#x, pre-Join diamonds=%d, initial pose=%v, admitted live diamonds=%d",
				earlyGive, earlyTeleport, earlyUUID, probe.beforeJoin, probe.earlyDiamonds, probe.initialPose, before)

			if len(probe.beforeJoin) != 0 {
				t.Errorf("target received packets before Join Game: %#x", probe.beforeJoin)
			}
			if probe.earlyDiamonds != 0 || before != 0 {
				t.Errorf("held give left diamonds in the target inventory: before Join=%d, live=%d", probe.earlyDiamonds, before)
			}
			if probe.initialPose == ([3]float64{12.25, 162, 9.75}) || probe.initialPose == ([3]float64{13.25, 163, 10.75}) {
				t.Errorf("held teleport moved the target to %v", probe.initialPose)
			}

			lateGive := pendingNameCommandReplies(t, &d, "give "+player+" minecraft:diamond 11", "")
			if !slices.Contains(lateGive, "commands.give.success.single") {
				t.Fatalf("admitted target give reply %v, want success", lateGive)
			}
			appearanceReadUntil(t, actor, func(packet protocol.Packet) bool {
				probe.observeInventory(packet)
				return probe.wireDiamonds() == before+11
			})
			after := probe.liveDiamonds(412)
			if after != before+11 || probe.wireDiamonds() != after {
				t.Fatalf("admitted give diamonds %d -> %d, owner wire %d, want exact gain of 11", before, after, probe.wireDiamonds())
			}

			for _, move := range []struct {
				target string
				pos    [3]float64
			}{
				{player, [3]float64{8.5, 161, 7.5}},
				{identity, [3]float64{9.5, 161, 8.5}},
			} {
				command := fmt.Sprintf("tp %s %g %g %g", move.target, move.pos[0], move.pos[1], move.pos[2])
				replies := pendingNameCommandReplies(t, &d, command, "")
				if !slices.Contains(replies, "commands.teleport.success.location.single") {
					t.Fatalf("admitted target teleport reply %v, want success for %s", replies, move.target)
				}
				appearanceReadUntil(t, actor, func(packet protocol.Packet) bool {
					if packet.ID != server.IDPlaySyncPos {
						return false
					}
					pose := decodeEndCreditsPose(t, packet.Data)
					return pose.flags&7 == 0 && pose.pos == move.pos
				})
			}
			appearanceFence(t, actor, "pending-name-admitted-control", nil)
			t.Logf("admitted give=%v, diamonds %d -> %d on owner wire/live NBT, admitted name and UUID teleports reached their exact positions",
				lateGive, before, after)
		})
	}
}

func pendingNameCommandReplies(t *testing.T, driver *movingBorderDriver, command, wantFailure string) []string {
	t.Helper()
	packets := driver.command(command)
	marker := fmt.Sprintf("border-fence-%d", driver.serial)
	var keys []string
	for _, packet := range packets {
		if packet.ID != server.IDPlaySystemChatCB || compactSaveLiteralToken(packet, marker) {
			continue
		}
		reader := bytes.NewReader(packet.Data)
		value, err := nbt.ReadUnnamed(reader)
		overlay, overlayErr := reader.ReadByte()
		if err != nil || overlayErr != nil || overlay != 0 || reader.Len() != 0 {
			t.Fatalf("%q malformed System Chat %x: %v/%v", command, packet.Data, err, overlayErr)
		}
		key, _, _ := componentArgs(fmt.Sprintf("%#x:%s", packet.ID, packet.Data))
		keys = append(keys, key)
		if wantFailure != "" && key == wantFailure {
			want := map[string]any{
				"color": "red",
				"text":  "",
				"extra": nbt.List{Elem: nbt.TagCompound, Items: []any{map[string]any{"translate": wantFailure}}},
			}
			if !reflect.DeepEqual(value, want) {
				t.Errorf("%q typed error = %#v, want %#v", command, value, want)
			}
		}
	}
	if len(keys) == 0 {
		t.Fatalf("%q has no reply before its command fence", command)
	}
	if wantFailure != "" && !slices.Equal(keys, []string{wantFailure}) {
		t.Errorf("%q reply keys = %v, want [%s]", command, keys, wantFailure)
	}
	return keys
}

type pendingNameProbe struct {
	t             *testing.T
	actor         playSession
	diamond       int32
	entity        int32
	inventory     [46]server.ItemStack
	beforeJoin    []int32
	earlyDiamonds int32
	initialPose   [3]float64
}

func (p *pendingNameProbe) observeInventory(packet protocol.Packet) {
	readGiveInventory(p.t, conformance.Packet{ID: packet.ID, Data: packet.Data}, &p.inventory)
}

func (p *pendingNameProbe) wireDiamonds() int32 {
	var count int32
	for _, stack := range p.inventory {
		if stack.ID == p.diamond {
			count += stack.Count
		}
	}
	return count
}

func (p *pendingNameProbe) release() {
	p.t.Helper()
	if err := p.actor.conn.SetDeadline(time.Now().Add(45 * time.Second)); err != nil {
		p.t.Fatal(err)
	}
	appearanceWrite(p.t, p.actor, server.IDConfigFinishAck, nil)
	for {
		packet, err := p.actor.pr.ReadPacket()
		if err != nil {
			p.t.Fatalf("waiting for first Join Game after Finish acknowledgment: %v, earlier packet IDs %#x", err, p.beforeJoin)
		}
		if packet.ID == server.IDPlayJoinGame {
			id, err := protocol.NewPacketReader(packet.Data).Int()
			if err != nil || id <= 0 {
				p.t.Fatalf("invalid Join Game entity %d: %v", id, err)
			}
			p.entity = id
			break
		}
		// Keep the full FIFO evidence through the first Play baseline.
		// A Configuration keepalive may already be in flight.
		if packet.ID == server.IDConfigKeepAliveCB && len(packet.Data) == 8 {
			appearanceWrite(p.t, p.actor, server.IDConfigKeepAliveSB, packet.Data)
			continue
		}
		p.beforeJoin = append(p.beforeJoin, packet.ID)
		p.observeInventory(packet)
	}
	p.earlyDiamonds = p.wireDiamonds()
	p.inventory = [46]server.ItemStack{}

	var synchronized bool
	appearanceReadUntil(p.t, p.actor, func(packet protocol.Packet) bool {
		p.observeInventory(packet)
		switch packet.ID {
		case server.IDPlaySyncPos:
			pose := decodeEndCreditsPose(p.t, packet.Data)
			if pose.flags&7 != 0 {
				p.t.Fatalf("initial Play position is relative: %+v", pose)
			}
			p.initialPose, synchronized = pose.pos, true
		case server.IDPlayUpdateAttributes:
			id, err := protocol.NewPacketReader(packet.Data).VarInt()
			return synchronized && err == nil && id == p.entity
		}
		return false
	})
	appearanceWrite(p.t, p.actor, server.IDPlayPlayerLoadedSB, nil)
	appearanceFence(p.t, p.actor, "pending-name-target-admitted", p.observeInventory)
}

func (p *pendingNameProbe) liveDiamonds(tx int32) int32 {
	p.t.Helper()
	var request protocol.Buffer
	request.VarInt(tx)
	request.VarInt(p.entity)
	appearanceWrite(p.t, p.actor, server.IDPlayEntityTagQuerySB, request.Bytes())
	var count int32
	appearanceReadUntil(p.t, p.actor, func(packet protocol.Packet) bool {
		p.observeInventory(packet)
		if packet.ID != server.IDPlayTagQueryCB {
			return false
		}
		reader := bytes.NewReader(packet.Data)
		id, idErr := protocol.ReadVarInt(reader)
		value, err := nbt.ReadUnnamed(reader)
		tag, ok := value.(map[string]any)
		if idErr != nil || err != nil || id != tx || !ok || reader.Len() != 0 {
			p.t.Fatalf("invalid owner tag query %d: id=%d type=%T rest=%d errors=%v/%v", tx, id, value, reader.Len(), idErr, err)
		}
		inventory, _ := tag["Inventory"].(nbt.List)
		for _, entry := range inventory.Items {
			stack, _ := entry.(map[string]any)
			if stack["id"] == "minecraft:diamond" {
				n, ok := stack["count"].(int32)
				if !ok || n <= 0 {
					p.t.Fatalf("invalid diamond count in owner tag query: %#v", stack)
				}
				count += n
			}
		}
		return true
	})
	return count
}
