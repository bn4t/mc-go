//go:build blackbox

package blackbox

import (
	"bytes"
	"errors"
	"io"
	"syscall"
	"testing"
	"time"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestJavaActiveIPv4BanParity(t *testing.T) {
	files := map[string]string{
		"ops.json":        opsJSONFor(configIPv4Operator),
		"banned-ips.json": "[]\n",
	}
	runJavaWhitelistFixture(t, files, func(t *testing.T, addr, dir string) {
		op := configurationIPv4Operator(t, addr)
		opStatus := offlineStatusSample(configIPv4Operator)
		for _, row := range []struct{ name, host, reason string }{
			{"LiveIPDefault", "127.0.0.2", ""},
			{"LiveIPCustom", "127.0.0.3", "Live IPv4 reason sample"},
		} {
			checkConfigurationIPv4Spare(t, addr, opStatus)
			actor := configurationIPv4Pending(t, addr, row.host, row.name)
			appearanceWrite(t, actor, server.IDConfigFinishAck, nil)
			if readCapacityPlay(t, actor, row.name) == 0 {
				t.Fatalf("%s disconnected before active admission", row.name)
			}
			visibilityPing(t, actor, 9420, nil)
			checkReentryStatus(t, addr, "before active address ban", opStatus, offlineStatusSample(row.name))
			addConfigurationIPv4Ban(t, op, dir, row.host, row.reason)
			checkActiveIPv4Disconnect(t, actor)
			checkConfigurationIPv4Spare(t, addr, opStatus)
			visibilityPing(t, op, 9421, nil)
		}
	})
}

func checkActiveIPv4Disconnect(t *testing.T, peer playSession) {
	t.Helper()
	readActiveIPv4Disconnect(t, peer, nil)
}

func readActiveIPv4Disconnect(t *testing.T, peer playSession, observe func(protocol.Packet)) {
	t.Helper()
	if err := peer.conn.SetDeadline(time.Now().Add(15 * time.Second)); err != nil {
		t.Fatal(err)
	}
	for {
		p, err := peer.pr.ReadPacket()
		if err != nil {
			t.Fatalf("active IPv4 ban read before disconnect: %v", err)
		}
		if p.ID != server.IDPlayDisconnect {
			if observe != nil {
				observe(p)
			}
			continue
		}
		r := bytes.NewReader(p.Data)
		body, err := nbt.ReadUnnamed(r)
		if err != nil || r.Len() != 0 {
			t.Fatalf("invalid active IPv4 Disconnect body %x: %v", p.Data, err)
		}
		next, err := peer.pr.ReadPacket()
		if !errors.Is(err, io.EOF) && !errors.Is(err, syscall.ECONNRESET) {
			t.Fatalf("after active IPv4 Disconnect next packet %#x, error %v, want closure", next.ID, err)
		}
		t.Logf("active IPv4 ban Play Disconnect %#x body %x typed %#v then %v", p.ID, p.Data, body, err)
		component, ok := body.(map[string]any)
		if !ok || len(component) != 1 || component["translate"] != "multiplayer.disconnect.ip_banned" {
			t.Errorf("active IPv4 ban disconnect = %#v, want ip_banned translation", body)
		}
		return
	}
}
