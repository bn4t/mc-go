//go:build blackbox

package blackbox

import (
	"bytes"
	"fmt"
	"testing"
	"time"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestAdvancementSelectorNamespaceParity(t *testing.T) {
	const operator, peerName = "AdvSelOp", "AdvSelPeer"
	const root, criterion = "minecraft:story/root", "crafting_table"
	runJavaWhitelistFixture(t, map[string]string{"ops.json": opsJSONFor(operator)}, func(t *testing.T, addr, _ string) {
		op, result := capacityLogin(t, addr, operator, "advancement selector operator")
		if result != "Play" {
			t.Fatalf("operator entered %s, want Play", result)
		}
		defer op.conn.Close()
		peer, result := capacityLogin(t, addr, peerName, "advancement selector peer")
		if result != "Play" {
			t.Fatalf("peer entered %s, want Play", result)
		}
		defer peer.conn.Close()
		visibilityPing(t, op, 71400, nil)
		visibilityPing(t, peer, 71401, nil)
		checkReentryStatus(t, addr, "two ready advancement selector players", offlineStatusSample(operator), offlineStatusSample(peerName))
		for _, conn := range []playSession{op, peer} {
			if err := conn.conn.SetDeadline(time.Now().Add(75 * time.Second)); err != nil {
				t.Fatal(err)
			}
		}
		serial := 0
		command := func(input string) (string, []any) {
			t.Helper()
			serial++
			marker := fmt.Sprintf("advancement-selector-fence-%d", serial)
			sendCommand(t, op.pw, input)
			sendCommand(t, op.pw, fmt.Sprintf("tellraw @s %q", marker))
			var key string
			var args []any
			count := 0
			appearanceReadUntil(t, op, func(packet protocol.Packet) bool {
				if packet.ID != server.IDPlaySystemChatCB {
					return false
				}
				reader := bytes.NewReader(packet.Data)
				root, err := nbt.ReadUnnamed(reader)
				overlay, flagErr := reader.ReadByte()
				if err != nil || flagErr != nil || overlay != 0 || reader.Len() != 0 {
					t.Fatalf("%s invalid System Chat body %x", input, packet.Data)
				}
				if componentPlain(root) == marker {
					return true
				}
				if got, values, ok := componentArgs(fmt.Sprintf("%#x:%s", packet.ID, packet.Data)); ok {
					key, args = got, values
					count++
					t.Logf("%s returned %s %v body %x", input, key, args, packet.Data)
				}
				return false
			})
			if count != 1 {
				t.Fatalf("%s produced %d translated replies before the fence, want one", input, count)
			}
			return key, args
		}
		checkCount := func(selector string, want int32) {
			t.Helper()
			key, args := command("execute if entity " + selector)
			if want == 0 && key == "commands.execute.conditional.fail" && len(args) == 0 {
				return
			}
			if want > 0 && key == "commands.execute.conditional.pass_count" && len(args) == 1 && unwrapComponentArgument(args[0]) == want {
				return
			}
			t.Errorf("%s returned %s %v, want %d selected", selector, key, args, want)
		}
		if key, _ := command(`summon minecraft:pig 3 -60 3 {NoAI:1b,Tags:["advselcontrol"]}`); key != "commands.summon.success" {
			t.Fatalf("non-player control summon returned %s", key)
		}
		checkCount("@a", 2)
		checkCount("@a[name=AdvSelAbsent]", 0)
		checkCount("@e[type=pig,tag=advselcontrol]", 1)
		checkCount("@e[type=pig,tag=advselcontrol,advancements={minecraft:story/root=false}]", 0)
		checkCount("@e[advancements={advsel:unregistered=false}]", 0)
		checkCount("@e[advancements={advsel:unregistered=true}]", 0)
		checkCount("@e[advancements={advsel:unregistered={crafting_table=false}}]", 0)
		checkCount("@e[advancements={minecraft:story/root={not_a_criterion=false}}]", 0)
		checkCount("@e[advancements={minecraft:story/root={not_a_criterion=true}}]", 0)
		checkCount("@e[advancements={minecraft:story/root={}}]", 2)
		checkProgress := func(done, incomplete int32) {
			t.Helper()
			for _, id := range []string{root, "story/root", ":story/root"} {
				checkCount("@e[advancements={"+id+"=false}]", incomplete)
				checkCount("@e[advancements={"+id+"=true}]", done)
				checkCount("@e[advancements={"+id+"={"+criterion+"=false}}]", incomplete)
				checkCount("@e[advancements={"+id+"={"+criterion+"=true}}]", done)
			}
		}
		checkProgress(0, 2)

		key, args := command("advancement grant " + peerName + " only " + root + " " + criterion)
		if key != "commands.advancement.grant.criterion.to.one.success" || len(args) != 3 ||
			componentPlain(unwrapComponentArgument(args[0])) != criterion || componentPlain(unwrapComponentArgument(args[2])) != peerName {
			t.Fatalf("criterion grant returned %s %v", key, args)
		}
		progress := advFlush{defs: map[string][]byte{}, prog: map[string]map[string]bool{}, removed: map[string]bool{}}
		appearanceReadUntil(t, peer, func(packet protocol.Packet) bool {
			if packet.ID != server.IDPlayUpdateAdvance {
				return false
			}
			decodeUpdateAdv(t, packet.Data, &progress)
			if progress.prog[root][criterion] {
				t.Logf("peer received Update Advancements %#x with obtained %s/%s", packet.ID, root, criterion)
				return true
			}
			return false
		})
		checkProgress(1, 1)
		checkCount("@a[name="+peerName+",advancements={minecraft:story/root={crafting_table=true}}]", 1)
		checkCount("@a[name="+operator+",advancements={minecraft:story/root={crafting_table=true}}]", 0)
		checkCount("@a[name="+operator+",advancements={minecraft:story/root={crafting_table=false}}]", 1)
		checkCount("@a[name="+peerName+",advancements={minecraft:story/root={crafting_table=false}}]", 0)
	})
}
