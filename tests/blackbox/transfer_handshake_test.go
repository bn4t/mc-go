package blackbox

import (
	"encoding/json"
	"errors"
	"io"
	"syscall"
	"testing"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestTransferHandshakeAdmissionParity(t *testing.T) {
	t.Run("disabled by default", func(t *testing.T) {
		tg := requireBlackbox(t)
		defer tg.cleanup()
		for _, target := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
			t.Run(target.name, func(t *testing.T) {
				c, pr, pw := client(t, target.addr)
				defer c.Close()
				if err := handshake(pw, server.NextTransfer); err != nil {
					t.Fatal(err)
				}
				p, err := pr.ReadPacket()
				if err != nil || p.ID != server.IDLoginDisconnect {
					t.Fatalf("transfer refusal packet = %#x, error %v", p.ID, err)
				}
				r := protocol.NewPacketReader(p.Data)
				reason, err := r.String()
				if err != nil || r.Remaining() != 0 {
					t.Fatalf("transfer refusal body = %x, error %v", p.Data, err)
				}
				var text struct {
					Translate string `json:"translate"`
				}
				if err := json.Unmarshal([]byte(reason), &text); err != nil || text.Translate != "multiplayer.disconnect.transfers_disabled" {
					t.Fatalf("transfer refusal reason = %s, error %v", reason, err)
				}
				p, err = pr.ReadPacket()
				if !errors.Is(err, io.EOF) && !errors.Is(err, syscall.ECONNRESET) {
					t.Fatalf("expected peer close after transfer refusal, received %#x, error %v", p.ID, err)
				}
			})
		}
	})

	t.Run("enabled by property", func(t *testing.T) {
		properties := blackboxProperties(t, "accepts-transfers=TrUe\n")
		tg := requireBlackboxCfg(t, map[string]string{"accepts-transfers": "TrUe"}, properties)
		defer tg.cleanup()
		const name = "TransferProbe"
		for _, target := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
			t.Run(target.name, func(t *testing.T) {
				c, pr, pw := loginStartIntent(t, target.addr, name, server.NextTransfer)
				defer c.Close()
				uuid, gotName := readLoginSuccess(t, pr, pw, target.name)
				if uuid != server.OfflineUUID(name) || gotName != name {
					t.Fatalf("transfer login identity = %x %q", uuid, gotName)
				}
				finishPlayLogin(t, target.name, pr, pw, 2)
				drainToJoinBlackbox(t, target.name, pr)
			})
		}
	})
}
