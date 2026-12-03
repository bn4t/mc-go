//go:build blackbox

package blackbox

import (
	"testing"
	"time"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestJavaPostBanReconnectInventoryParity(t *testing.T) {
	const name = "BanReturnActor"
	const reason = "reconnect inventory sample"
	files := map[string]string{
		"ops.json": opsJSONFor(configIPv4Operator, name),
	}
	runJavaWhitelistFixture(t, files, func(t *testing.T, addr, _ string) {
		op := configurationIPv4Operator(t, addr)
		actor := postBanReconnectPlayer(t, addr, name)
		sendCommand(t, actor.pw, "item replace entity @s hotbar.0 with minecraft:emerald 2")
		sendCommand(t, actor.pw, "item replace entity @s hotbar.4 with minecraft:diamond 3")
		var slot protocol.Buffer
		slot.Short(4)
		appearanceWrite(t, actor, server.IDPlayHeldChangeSB, slot.Bytes())
		deadline := time.Now().Add(8 * time.Second)
		for !reentrySelectionMatches(t, actor, "ban-return-before", nil) {
			if time.Now().After(deadline) {
				t.Fatal("the original actor did not expose the two item stacks and selected slot")
			}
		}
		checkReentryStatus(t, addr, "before ban", offlineStatusSample(configIPv4Operator), offlineStatusSample(name))
		checkActiveProfileBanReply(t, op, "ban "+name+" "+reason, name, reason)
		checkActiveProfileBanDisconnect(t, actor)
		t.Log("original actor received its terminal packet and EOF with its local write side open")
		checkAdminCommandReply(t, op, "pardon "+name, "commands.pardon.success", name)
		replacement := postBanReconnectPlayer(t, addr, name)
		if !reentrySelectionMatches(t, replacement, "ban-return-after", nil) {
			t.Error("replacement profile lost the selected slot or one of its two inventory stacks")
		} else {
			t.Log("replacement profile retained selected slot 4, two emeralds and three diamonds")
		}
		checkReentryStatus(t, addr, "after reconnect", offlineStatusSample(configIPv4Operator), offlineStatusSample(name))
	})
}

func postBanReconnectPlayer(t *testing.T, addr, name string) playSession {
	t.Helper()
	p := configurationIPv4Pending(t, addr, "127.0.0.2", name)
	appearanceWrite(t, p, server.IDConfigFinishAck, nil)
	if readCapacityPlay(t, p, name) == 0 {
		t.Fatalf("%s failed to enter Play", name)
	}
	visibilityPing(t, p, 9752, nil)
	return p
}
