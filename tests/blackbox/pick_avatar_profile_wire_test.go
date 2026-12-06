package blackbox

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestPickAvatarProfileWireParity(t *testing.T) {
	const actor, subject = "ProfileReceiver", "ProfileSubject"
	targets := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor(actor)}, func(s *server.Server) {
		s.OpsRequired = true
		s.SetOpLevel(actor, 4)
	})
	defer targets.cleanup()
	run := func(addr string) string {
		t.Helper()
		peer := openChatTestPeer(t, addr, actor)
		other := openChatTestPeer(t, addr, subject)
		tracksSubject := func(packet conformance.Packet) bool {
			if packet.ID != server.IDPlaySpawnEntity {
				return false
			}
			id, err := protocol.NewPacketReader(packet.Data).VarInt()
			return err == nil && id == other.EntityID
		}
		var tracking bool
		for _, cmd := range []string{"gamemode creative", "setblock 0 69 0 stone", "setblock 0 69 1 stone",
			"tp @s 0.5 70 0.5", "tp " + subject + " 0.5 70 1.5"} {
			for _, p := range capturePlayCommand(t, peer, cmd, server.IDPlaySpawnEntity, server.IDPlaySyncPos) {
				tracking = tracking || tracksSubject(p)
			}
		}
		if !tracking {
			wait, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			if _, err := peer.WaitPacket(wait, tracksSubject); err != nil {
				t.Fatalf("waiting for tracked avatar: %v", err)
			}
		}
		if err := peer.Move(.5, 70, .5, 0, 0, true); err != nil {
			t.Fatal(err)
		}
		if err := other.Move(.5, 70, 1.5, 0, 0, true); err != nil {
			t.Fatal(err)
		}
		for _, step := range []struct{ predicate, marker string }{
			{`if entity @s[gamemode=creative,nbt={OnGround:1b}]`, "avatar pick actor ready"},
			{`at @s if entity @a[name=ProfileSubject,distance=..2]`, "avatar pick subject ready"},
		} {
			var replies []string
			for _, p := range capturePlayCommand(t, peer, fmt.Sprintf("execute %s run tellraw @s %q", step.predicate, step.marker)) {
				if p.ID == server.IDPlaySystemChatCB {
					replies = append(replies, chatTextBlackbox(t, p.Data))
				}
			}
			if len(replies) != 1 || replies[0] != step.marker {
				t.Fatalf("avatar pick readiness query %q returned %q", step.predicate, replies)
			}
		}
		const success = "commands.fetchprofile.entity.success"
		profile := func(packets []conformance.Packet) []byte {
			t.Helper()
			for _, p := range packets {
				if p.ID == server.IDPlaySetHeldItemCB || p.ID == server.IDPlayContainerSlot {
					t.Fatalf("avatar pick changed inventory with packet %#x, body %x", p.ID, p.Data)
				}
				if p.ID == server.IDPlaySystemChatCB && chatKey(p.Data) == success {
					return p.Data
				}
			}
			return nil
		}
		sendPick := func(flag byte) {
			t.Helper()
			var b protocol.Buffer
			b.VarInt(other.EntityID)
			b.Byte(flag)
			sendChatWirePacket(t, peer, server.IDPlayPickItemFromEntitySB, b.Bytes())
		}
		checkSilent := func(flag byte) []byte {
			t.Helper()
			sendPick(flag)
			return profile(capturePlayCommand(t, peer, "version", server.IDPlaySetHeldItemCB, server.IDPlayContainerSlot))
		}
		if got := checkSilent(0); got != nil {
			t.Fatalf("avatar pick without include-data sent %x", got)
		}
		want := profile(capturePlayCommand(t, peer, "fetchprofile entity "+subject))
		sendPick(1)
		receipt, cancelReceipt := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancelReceipt()
		p, err := peer.WaitPacket(receipt, func(p conformance.Packet) bool {
			return p.ID == server.IDPlaySetHeldItemCB || p.ID == server.IDPlayContainerSlot ||
				p.ID == server.IDPlaySystemChatCB && chatKey(p.Data) == success
		})
		if err != nil {
			t.Fatalf("waiting for include-data avatar profile: %v", err)
		}
		got := profile([]conformance.Packet{p})
		if len(want) == 0 || !bytes.Equal(got, want) {
			t.Fatalf("include-data avatar profile has %d bytes and differs from the %d-byte command profile", len(got), len(want))
		}
		capturePlayCommand(t, peer, "gamemode survival")
		if got := checkSilent(1); got != nil {
			t.Fatalf("survival operator received avatar profile %x", got)
		}
		tree, ok := componentTree(fmt.Sprintf("%#x:%s", server.IDPlaySystemChatCB, got), true)
		if !ok || !strings.Contains(tree, subject) || !strings.Contains(tree, "commands.fetchprofile.copy_text") {
			t.Fatalf("incomplete avatar profile component %s", tree)
		}
		return tree
	}
	want, got := run(targets.vanilla), run(targets.mcgo)
	if got != want {
		t.Fatalf("avatar profile differs\nvanilla: %s\nmc-go: %s", want, got)
	}
}
