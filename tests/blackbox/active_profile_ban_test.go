//go:build blackbox

package blackbox

import (
	"bytes"
	"errors"
	"io"
	"reflect"
	"strconv"
	"testing"
	"time"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestJavaActiveProfileBanParity(t *testing.T) {
	const custom = "Live profile ban sample"
	files := map[string]string{
		"ops.json":            opsJSONFor(configIPv4Operator),
		"banned-players.json": "[]\n",
	}
	runJavaWhitelistFixture(t, files, func(t *testing.T, addr, dir string) {
		op := configurationIPv4Operator(t, addr)
		opRow := offlineStatusSample(configIPv4Operator)
		wantRecords := make(map[statusSampleJSON]string)
		for index, row := range []struct {
			label, name, suffix, savedReason string
			commandReason                    any
		}{
			{"literal", "LiveBanLiteral", " " + custom, strconv.Quote(custom), custom},
			{"omitted", "LiveBanDefault", "", "", map[string]any{"translate": lateBanDefaultReason}},
		} {
			t.Run(row.label, func(t *testing.T) {
				checkConfigurationIPv4Spare(t, addr, opRow)
				actor := configurationIPv4Pending(t, addr, "127.0.0.2", row.name)
				defer actor.conn.Close()
				appearanceWrite(t, actor, server.IDConfigFinishAck, nil)
				if readCapacityPlay(t, actor, row.name) == 0 {
					t.Fatalf("%s did not enter Play", row.name)
				}
				visibilityPing(t, actor, int64(9640+index), nil)
				actorRow := offlineStatusSample(row.name)
				checkReentryStatus(t, addr, "before connected profile ban", opRow, actorRow)
				if status := fetchStatus(t, addr); status.Players.Online != 2 || status.Players.Max != 2 {
					t.Fatalf("pre-ban Status = %d/%d, want 2/2", status.Players.Online, status.Players.Max)
				}
				checkActiveProfileBanReply(t, op, "ban "+row.name+row.suffix, row.name, row.commandReason)
				wantRecords[actorRow] = row.savedReason
				checkProfileBanRecords(t, dir, wantRecords)
				checkActiveProfileBanDisconnect(t, actor)
				checkConfigurationIPv4Spare(t, addr, opRow)
				visibilityPing(t, op, int64(9650+index), nil)
			})
		}
	})
}

func checkActiveProfileBanReply(t *testing.T, op playSession, command, name string, want any) {
	t.Helper()
	sendCommand(t, op.pw, command)
	appearanceReadUntil(t, op, func(p protocol.Packet) bool {
		if p.ID != server.IDPlaySystemChatCB {
			return false
		}
		r := bytes.NewReader(p.Data)
		root, err := nbt.ReadUnnamed(r)
		component, _ := root.(map[string]any)
		if err != nil || component["translate"] != "commands.ban.success" {
			return false
		}
		overlay, err := r.ReadByte()
		if err != nil || overlay != 0 || r.Len() != 0 {
			t.Fatalf("%s invalid System Chat body %x", command, p.Data)
		}
		args := nbtArgs(component)
		if len(args) != 2 || unwrapComponentArgument(args[0]) != name || !reflect.DeepEqual(unwrapComponentArgument(args[1]), want) {
			t.Fatalf("%s translated arguments = %#v, want %s and %#v", command, args, name, want)
		}
		t.Logf("%s System Chat id=%#x raw %x typed %#v", command, p.ID, p.Data, root)
		return true
	})
}

func checkActiveProfileBanDisconnect(t *testing.T, actor playSession) {
	t.Helper()
	if err := actor.conn.SetDeadline(time.Now().Add(15 * time.Second)); err != nil {
		t.Fatal(err)
	}
	for {
		p, err := actor.pr.ReadPacket()
		if err != nil {
			t.Fatalf("connected profile ban before Play Disconnect: %v", err)
		}
		if p.ID != server.IDPlayDisconnect {
			continue
		}
		r := bytes.NewReader(p.Data)
		body, err := nbt.ReadUnnamed(r)
		if err != nil || r.Len() != 0 {
			t.Fatalf("invalid active profile ban Disconnect body %x: %v", p.Data, err)
		}
		next, err := actor.pr.ReadPacket()
		if !errors.Is(err, io.EOF) {
			t.Fatalf("after active profile Disconnect next packet %#x, error %v, want EOF", next.ID, err)
		}
		t.Logf("connected profile ban Play Disconnect %#x raw %x typed %#v then %v", p.ID, p.Data, body, err)
		want := map[string]any{"translate": "multiplayer.disconnect.banned"}
		if !reflect.DeepEqual(body, want) {
			t.Errorf("connected profile ban Disconnect = %#v, want %#v", body, want)
		}
		return
	}
}
