//go:build blackbox

package blackbox

import (
	"context"
	"strconv"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestJavaPlayerIdleActivityParity(t *testing.T) {
	runJavaIdleProbe(t, checkJavaIdleActivity)
}

func checkJavaIdleActivity(t *testing.T, addr, path string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	if value := idleProbeProperty(t, path); value != "1" {
		t.Fatalf("configured player-idle-timeout=%q, want 1", value)
	}
	op := idleProbeOpen(t, ctx, addr, idleOperator)
	transport := idleProbeOpen(t, ctx, addr, idleTransport)
	speaker := idleProbeOpen(t, ctx, addr, "IdleSpeaker")
	hotbar := idleProbeOpen(t, ctx, addr, "IdleHotbar")
	checkIdleProbeRoster(t, addr, "initial Play", []*idleProbePeer{op, transport, speaker, hotbar})

	checkpoint := time.NewTimer(74 * time.Second)
	defer checkpoint.Stop()
	<-time.After(28 * time.Second)
	if slot := idleActivitySlot(t, op, hotbar.client.Username()); slot != 0 {
		t.Fatalf("fresh hotbar selected slot=%d, want 0", slot)
	}
	idleActivityChat(t, speaker, op)
	var selection protocol.Buffer
	selection.Short(4)
	mixedSend(t, hotbar.client, server.IDPlayHeldChangeSB, selection.Bytes())
	deadline := time.Now().Add(4 * time.Second)
	var selected int
	for time.Now().Before(deadline) {
		selected = idleActivitySlot(t, op, hotbar.client.Username())
		if selected == 4 {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if selected != 4 {
		t.Fatalf("authoritative SelectedItemSlot=%d after one change, want 4", selected)
	}
	t.Logf("%s changed authoritative SelectedItemSlot 0 -> %d after one packet %x", hotbar.client.Username(), selected, selection.Bytes())

	<-checkpoint.C
	checkIdleProbePeer(t, transport, "enabled window transport-only", false)
	checkIdleProbePeer(t, op, "enabled window operator control", true)
	for i, peer := range []*idleProbePeer{speaker, hotbar} {
		peer.ping(t, 9700+int64(i))
		if peer.pongs != 1 {
			t.Errorf("%s did not return the checkpoint Pong", peer.client.Username())
		}
		checkIdleProbePeer(t, peer, "enabled window measured action", true)
	}
	checkIdleProbeRoster(t, addr, "enabled window", []*idleProbePeer{op, speaker, hotbar})
}

func idleActivityChat(t *testing.T, speaker, listener *idleProbePeer) {
	t.Helper()
	const message = "idle activity hello"
	var body protocol.Buffer
	body.String(message)
	body.Long(time.Now().UnixMilli())
	body.Long(0)     // salt
	body.Bool(false) // no signature
	body.VarInt(0)   // no acknowledged messages
	body.Raw([]byte{0, 0, 0})
	body.Byte(0) // acknowledgement checksum
	mixedSend(t, speaker.client, server.IDPlayChatMessageSB, body.Bytes())
	listener.read(t, false, func(p conformance.Packet) bool {
		if p.ID != server.IDPlayPlayerChatCB || visibilityPlayerText(t, p.Data) != message {
			return false
		}
		r := protocol.NewPacketReader(p.Data)
		_, _ = r.VarInt()
		uuid, err := r.UUID()
		if err != nil || uuid != server.OfflineUUID(speaker.client.Username()) {
			t.Fatalf("Player Chat sender UUID=%x, error %v", uuid, err)
		}
		t.Logf("%s received unsigned Player Chat %#x sender=%s text=%q raw=%x", listener.client.Username(), p.ID, server.DashUUID(uuid), message, p.Data)
		return true
	})
}

func idleActivitySlot(t *testing.T, op *idleProbePeer, name string) int {
	t.Helper()
	receipt := idleProbeCommand(t, op, "data get entity "+name+" SelectedItemSlot", "commands.data.entity.query")
	args := nbtArgs(receipt)
	if len(args) != 2 {
		t.Fatalf("missing arguments in SelectedItemSlot receipt %#v", receipt)
	}
	slot, err := strconv.Atoi(mobKBComponentTextBB(args[1]))
	if err != nil {
		t.Fatalf("invalid SelectedItemSlot receipt %#v: %v", receipt, err)
	}
	return slot
}
