// LivingEntity.detectEquipmentUpdates — the per-tick equipment diff,
// measured on the vanilla 26.2 jar (LivingEntity.java):
//
//   - each slot's stack is diffed against lastEquipmentItems with
//     ItemStack.matches (item + components, count-insensitive); only
//     changed slots pack into ONE ClientboundSetEquipmentPacket, in
//     slot-ordinal order.
//   - handleHandSwap: when mainhand AND offhand both changed and each
//     new stack matches the other's previous, the two entries leave
//     changedItems and tracking players get entity_event 55
//     (SWAP_HANDS) instead — no set_equipment at all.
//   - a count-only change (eat, pickup) or a switch between like
//     stacks emits nothing.
//
// Pinned here: player A mutates equipment while player B watches A's
// entity — held-slot switches emit a one-entry delta, an
// empty-to-empty switch emits nothing, an armor write emits one
// entry, and SWAP_HELD_ITEMS emits entity_event 55 with no
// set_equipment.
package blackbox

import (
	"net"
	"testing"
	"time"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

// equipObs is what one observation window collected about set_equipment
// and entity_event traffic: per-eid lists of (slot,item) packet entries
// and entity_event statuses.
type equipObs struct {
	equips       map[int32][][]equipEntry // eid -> packets -> entries
	events       map[int32][]byte         // eid -> statuses
	viewerEquips map[int32][][]equipEntry
	viewerAdds   map[[16]byte]int32
	ownerSlots   map[int16]string
	statsPackets int
	viewerStats  int
	playTimes    []int32
}

type equipEntry struct {
	slot int
	name string
}

type equipClients struct {
	position [2][3]float64
	known    [2][3]bool
}

func equipWatch(t *testing.T, v *vehPair, clients *equipClients, window time.Duration) equipObs {
	t.Helper()
	o := equipObs{
		equips:       map[int32][][]equipEntry{},
		events:       map[int32][]byte{},
		viewerEquips: map[int32][][]equipEntry{},
		viewerAdds:   map[[16]byte]int32{},
		ownerSlots:   map[int16]string{},
	}
	end := time.Now().Add(window)
	for time.Now().Before(end) {
		for index, c := range []struct {
			c  net.Conn
			pr *protocol.Reader
			pw *protocol.Writer
		}{{v.ca, v.pra, v.pwa}, {v.cb, v.prb, v.pwb}} {
			_ = c.c.SetReadDeadline(time.Now().Add(15 * time.Millisecond))
			for {
				p, err := c.pr.ReadPacket()
				if err != nil {
					if ne, ok := err.(net.Error); ok && ne.Timeout() {
						break
					}
					t.Fatalf("equipment client %d read: %v", index, err)
				}
				switch int32(p.ID) {
				case server.IDPlayKeepAliveCB:
					_ = c.pw.WritePacket(server.IDPlayKeepAliveSB, p.Data)
				case server.IDPlayChunkBatchDone:
					_ = ackChunkBatch(c.pw)
				case server.IDPlaySyncPos:
					id, position, known, valid := resolveSinkTeleport(p.Data, clients.position[index], clients.known[index])
					if !valid {
						t.Fatalf("equipment client %d invalid teleport", index)
					}
					clients.position[index], clients.known[index] = position, known
					var b protocol.Buffer
					b.VarInt(id)
					if err := c.pw.WritePacket(server.IDPlayTeleportConfirmSB, b.Bytes()); err != nil {
						t.Fatal(err)
					}
					if known[0] && known[1] && known[2] {
						var move protocol.Buffer
						for _, coordinate := range position {
							move.Double(coordinate)
						}
						move.Byte(0)
						if err := c.pw.WritePacket(server.IDPlayMovePosSB, move.Bytes()); err != nil {
							t.Fatal(err)
						}
					}
				case 1: // add_entity
					r := protocol.NewPacketReader(p.Data)
					eid, _ := r.VarInt()
					ub, _ := r.UUID()
					if index == 1 {
						o.viewerAdds[ub] = eid
					}
				case server.IDPlayContainerSlot:
					if index != 0 {
						break
					}
					r := protocol.NewPacketReader(p.Data)
					window, e1 := r.VarInt()
					_, e2 := r.VarInt()
					slot, e3 := r.Short()
					stack, _, _, _, e4 := readSlotBBComps(r)
					if e1 != nil || e2 != nil || e3 != nil || e4 != nil {
						t.Fatalf("invalid owner slot packet: %v %v %v %v", e1, e2, e3, e4)
					}
					if window == 0 {
						name := ""
						if !stack.Empty() {
							name, _ = world.ItemName(stack.ID)
						}
						o.ownerSlots[slot] = name
					}
				case server.IDPlaySetPlayerInventory:
					if index != 0 {
						break
					}
					r := protocol.NewPacketReader(p.Data)
					slot, e1 := r.VarInt()
					stack, _, _, _, e2 := readSlotBBComps(r)
					if e1 != nil || e2 != nil {
						t.Fatalf("invalid owner inventory packet: %v %v", e1, e2)
					}
					if slot >= 0 && slot < 9 {
						name := ""
						if !stack.Empty() {
							name, _ = world.ItemName(stack.ID)
						}
						o.ownerSlots[int16(slot)+36] = name
					}
				case server.LatestVersion().IDs.PlayAwardStats:
					if index != 0 {
						o.viewerStats++
						break
					}
					o.statsPackets++
					r := protocol.NewPacketReader(p.Data)
					n, err := r.VarInt()
					if err != nil || n < 0 || n > 100000 {
						t.Fatalf("invalid stats count: %d %v", n, err)
					}
					for i := int32(0); i < n; i++ {
						category, e1 := r.VarInt()
						id, e2 := r.VarInt()
						value, e3 := r.VarInt()
						if e1 != nil || e2 != nil || e3 != nil {
							t.Fatal("invalid stats row")
						}
						if category == 8 && id == server.CustomStatIDs["play_time"] {
							o.playTimes = append(o.playTimes, value)
						}
					}
				case server.IDPlaySetEquipment:
					r := protocol.NewPacketReader(p.Data)
					ee, _ := r.VarInt()
					var entries []equipEntry
					for {
						slot, err := r.Byte()
						if err != nil {
							break
						}
						last := slot&0x80 == 0
						slot &= 0x7F
						st, _, _, _, err := readSlotBBComps(r)
						if err != nil {
							break
						}
						name := ""
						if !st.Empty() {
							name, _ = world.ItemName(st.ID)
						}
						entries = append(entries, equipEntry{int(slot), name})
						if last {
							break
						}
					}
					if len(entries) > 0 {
						o.equips[ee] = append(o.equips[ee], entries)
						if index == 1 {
							o.viewerEquips[ee] = append(o.viewerEquips[ee], entries)
						}
					}
				case server.IDPlayEntityEvent:
					r := protocol.NewPacketReader(p.Data)
					ee, _ := r.Int()
					st, _ := r.Byte()
					o.events[ee] = append(o.events[ee], st)
				}
			}
			_ = c.c.SetReadDeadline(time.Time{})
		}
	}
	return o
}

// sendHeldSwitch writes a set_carried_item selecting hotbar slot n.
func sendHeldSwitch(pw *protocol.Writer, n int16) {
	var b protocol.Buffer
	b.Short(n)
	_ = pw.WritePacket(server.IDPlayHeldChangeSB, b.Bytes())
}

// sendSwapHands writes player_action SWAP_ITEM_WITH_OFFHAND — the
// {action, pos, face, sequence} shape vanilla 26.2 expects.
func sendSwapHands(pw *protocol.Writer) {
	var b protocol.Buffer
	b.VarInt(6)
	b.Position(0, 0, 0)
	b.Byte(0)
	b.VarInt(0)
	_ = pw.WritePacket(server.IDPlayPlayerActionSB, b.Bytes())
}

func TestPlayerEquipDeltaParity(t *testing.T) {
	targets := requireBlackboxFiles(t, nil, map[string]string{
		"ops.json": opsJSONFor("BOATA", "BOATB"),
	}, nil)
	defer targets.cleanup()

	run := func(t *testing.T, addr string) {
		v := joinVehPair(t, addr)
		var clients equipClients
		sendClientInformation(t, v.pwa)
		sendClientInformation(t, v.pwb)
		uuidA := server.OfflineUUID("BOATA")
		var aEID int32
		var request protocol.Buffer
		request.VarInt(1)
		for _, pw := range []*protocol.Writer{v.pwa, v.pwb} {
			if err := pw.WritePacket(server.IDPlayClientStatusSB, request.Bytes()); err != nil {
				t.Fatal(err)
			}
		}
		ownerReady, viewerReady := false, false
		deadline := time.Now().Add(20 * time.Second)
		for time.Now().Before(deadline) && (!ownerReady || !viewerReady) {
			o := equipWatch(t, v, &clients, 100*time.Millisecond)
			ownerReady = ownerReady || o.statsPackets > 0
			viewerReady = viewerReady || o.viewerStats > 0
			if eid := o.viewerAdds[uuidA]; eid != 0 {
				aEID = eid
			}
		}
		if !ownerReady || !viewerReady {
			t.Fatalf("missing play admission receipts: owner=%t viewer=%t", ownerReady, viewerReady)
		}

		sendCommand(t, v.pwa, "fill 2 -61 6 12 -61 12 minecraft:stone")
		sendCommand(t, v.pwa, "tp BOATA 4.5 -60 8 0 0")
		sendCommand(t, v.pwa, "tp BOATB 8.5 -60 8 0 0")

		// Retain B's tracking receipt while both clients confirm and echo
		// their resolved teleports. Initial join does not establish visibility
		// at the arena, so also require each target position on its own stream.
		// The integer z argument is centered to 8.5 by the command parser.
		wantPositions := [2][3]float64{{4.5, -60, 8.5}, {8.5, -60, 8.5}}
		deadline = time.Now().Add(20 * time.Second)
		for time.Now().Before(deadline) && (aEID == 0 || clients.position != wantPositions) {
			o := equipWatch(t, v, &clients, 300*time.Millisecond)
			if eid := o.viewerAdds[uuidA]; eid != 0 {
				aEID = eid
			}
		}
		if aEID == 0 {
			t.Fatalf("never saw BOATA's add_entity on BOATB's conn; positions=%v known=%v", clients.position, clients.known)
		}
		if clients.position != wantPositions {
			t.Fatalf("missing arena position receipts: positions=%v known=%v", clients.position, clients.known)
		}
		t.Logf("viewer tracks eid=%d; position receipts=%v", aEID, clients.position)

		// A statistics response is a receipt from the packet owner, not a
		// command reply which can overtake a queued held-slot packet. Fold
		// the observer stream throughout every wait rather than dropping it.
		waitStats := func(requirePlay bool, consume func(equipObs)) int32 {
			deadline := time.Now().Add(15 * time.Second)
			for time.Now().Before(deadline) {
				var request protocol.Buffer
				request.VarInt(1)
				if err := v.pwa.WritePacket(server.IDPlayClientStatusSB, request.Bytes()); err != nil {
					t.Fatal(err)
				}
				for time.Now().Before(deadline) {
					o := equipWatch(t, v, &clients, 100*time.Millisecond)
					consume(o)
					if o.statsPackets > 0 {
						if !requirePlay {
							return -1
						}
						if len(o.playTimes) > 0 {
							return o.playTimes[len(o.playTimes)-1]
						}
						break // the response may have no dirty play_time yet
					}
				}
			}
			t.Fatal("missing owner statistics response or play_time")
			return -1
		}
		waitFrames := func(consume func(equipObs)) (int32, int32) {
			first := waitStats(true, consume)
			deadline := time.Now().Add(15 * time.Second)
			for time.Now().Before(deadline) {
				last := waitStats(true, consume)
				if last-first >= 2 {
					return first, last
				}
			}
			t.Fatal("owner play_time did not advance by two player frames")
			return 0, 0
		}

		sendHeldSwitch(v.pwa, 0)
		waitStats(false, func(equipObs) {})

		// Two distinct held stacks; offhand stays empty for now. Observe
		// both owner slot updates and B's cobblestone equipment delta before
		// starting probe 1: the setup delta can otherwise arrive in its window.
		sendCommand(t, v.pwa, "item replace entity BOATA hotbar.0 with minecraft:cobblestone")
		sendCommand(t, v.pwa, "item replace entity BOATA hotbar.1 with minecraft:dirt")
		ownerSlots := map[int16]string{}
		var setupPackets [][]equipEntry
		collectSetup := func(o equipObs) {
			setupPackets = append(setupPackets, o.viewerEquips[aEID]...)
			for slot, name := range o.ownerSlots {
				ownerSlots[slot] = name
			}
		}
		deadline = time.Now().Add(15 * time.Second)
		for time.Now().Before(deadline) && (ownerSlots[36] != "cobblestone" || ownerSlots[37] != "dirt" || len(setupPackets) == 0) {
			collectSetup(equipWatch(t, v, &clients, 100*time.Millisecond))
		}
		first, last := waitFrames(collectSetup)
		t.Logf("setup: owner slots=%v observer equips=%v play_time=%d->%d", ownerSlots, setupPackets, first, last)
		if ownerSlots[36] != "cobblestone" || ownerSlots[37] != "dirt" {
			t.Fatalf("missing owner setup slot receipts: %v", ownerSlots)
		}
		if len(setupPackets) != 1 || len(setupPackets[0]) != 1 || setupPackets[0][0] != (equipEntry{0, "cobblestone"}) {
			t.Fatalf("setup equipment=%v; want one observer packet with {slot0,cobblestone}", setupPackets)
		}

		// Probe 1: held 0 -> 1 swaps cobblestone for dirt in the
		// mainhand. Vanilla emits exactly one set_equipment carrying
		// the single changed slot.
		sendHeldSwitch(v.pwa, 1)
		o := equipWatch(t, v, &clients, 1500*time.Millisecond)
		got := o.equips[aEID]
		if len(got) != 1 || len(got[0]) != 1 || got[0][0].slot != 0 || got[0][0].name != "dirt" {
			t.Fatalf("held switch -> equips=%v; want one packet with {slot0,dirt}", got)
		}
		t.Logf("held 0->1: equips=%v", got)

		// Probe 2: held 1 -> 2 changes dirt for empty — one entry,
		// empty stack.
		sendHeldSwitch(v.pwa, 2)
		o = equipWatch(t, v, &clients, 1500*time.Millisecond)
		got = o.equips[aEID]
		if len(got) != 1 || len(got[0]) != 1 || got[0][0].slot != 0 || got[0][0].name != "" {
			t.Fatalf("held->empty switch -> equips=%v; want one packet with {slot0,empty}", got)
		}
		t.Logf("held 1->2: equips=%v", got)

		// Probe 3: held 2 -> 3 is empty -> empty — no emit at all.
		sendHeldSwitch(v.pwa, 3)
		var emptyPackets [][]equipEntry
		first, last = waitFrames(func(o equipObs) {
			emptyPackets = append(emptyPackets, o.equips[aEID]...)
		})
		o = equipWatch(t, v, &clients, 1200*time.Millisecond)
		o.equips[aEID] = append(emptyPackets, o.equips[aEID]...)
		if got := o.equips[aEID]; len(got) != 0 {
			t.Fatalf("empty->empty switch emitted set_equipment: %v", got)
		}
		t.Logf("held 2->3: equips=%v play_time=%d->%d", o.equips[aEID], first, last)

		// Probe 4: an armor write emits the one changed slot.
		sendCommand(t, v.pwa, "item replace entity BOATA armor.head with minecraft:leather_helmet")
		o = equipWatch(t, v, &clients, 1500*time.Millisecond)
		got = o.equips[aEID]
		if len(got) != 1 || len(got[0]) != 1 || got[0][0].slot != 5 || got[0][0].name != "leather_helmet" {
			t.Fatalf("armor.head write -> equips=%v; want one packet with {slot5,leather_helmet}", got)
		}
		t.Logf("armor.head: equips=%v", got)

		// Probe 5: arm the offhand, then SWAP_HELD_ITEMS. The held
		// slot is 3 (empty mainhand); give it a stack first so the
		// swap is stack-for-stack.
		sendCommand(t, v.pwa, "item replace entity BOATA hotbar.3 with minecraft:cobblestone")
		sendCommand(t, v.pwa, "item replace entity BOATA weapon.offhand with minecraft:torch")
		_ = equipWatch(t, v, &clients, 1500*time.Millisecond) // drain both deltas
		sendSwapHands(v.pwa)
		o = equipWatch(t, v, &clients, 1500*time.Millisecond)
		if got := o.equips[aEID]; len(got) != 0 {
			t.Fatalf("hand swap emitted set_equipment: %v; want entity_event 55 only", got)
		}
		saw55 := false
		for _, st := range o.events[aEID] {
			if st == 55 {
				saw55 = true
			}
		}
		if !saw55 {
			t.Fatalf("hand swap emitted no entity_event 55; events=%v", o.events[aEID])
		}
		t.Logf("hand swap: equips=%v events=%v", o.equips[aEID], o.events[aEID])
	}

	t.Run("vanilla", func(t *testing.T) { run(t, targets.vanilla) })
	t.Run("mc-go", func(t *testing.T) { run(t, targets.mcgo) })
}
