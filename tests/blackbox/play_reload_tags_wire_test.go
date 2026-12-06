package blackbox

import (
	"bytes"
	"context"
	"reflect"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/server"
)

func TestPlayReloadTagsWireParity(t *testing.T) {
	const op = "ReloadTagsWire"
	const updateTags = 0x86
	targets := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor(op)}, nil)
	defer targets.cleanup()

	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			peer := openChatTestPeer(t, target.addr, op)
			var before map[string]map[string][]int32
			for _, p := range peer.ConfigurationPackets() {
				if p.ID == server.IDConfigUpdateTags {
					r := bytes.NewReader(p.Data)
					before = readRegistryTags(t, r)
					if r.Len() != 0 {
						t.Fatalf("Configuration Update Tags has %d trailing bytes", r.Len())
					}
				}
			}
			if len(before) == 0 {
				t.Fatal("initial tag catalog is empty")
			}

			// Leave one connection at Login Success and another waiting to
			// answer Known Packs while the admitted player requests reload.
			login, loginReader, loginWriter := loginStart(t, target.addr, "ReloadLogin")
			defer login.Close()
			readLoginSuccess(t, loginReader, loginWriter, target.addr)
			config, configReader, configWriter := loginStart(t, target.addr, "ReloadConfig")
			defer config.Close()
			readLoginSuccess(t, configReader, configWriter, target.addr)
			if err := configWriter.WritePacket(server.IDLoginAcknowledged, nil); err != nil {
				t.Fatal(err)
			}
			_, configPrefix := scanConfigForKnownPacks(t, target.name, configReader)

			if err := peer.Command("reload"); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			updated, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool {
				return p.ID == updateTags || p.ID == server.IDPlayDisconnect
			})
			if err != nil || updated.ID != updateTags {
				t.Fatalf("reload yielded packet %#x, error %v", updated.ID, err)
			}
			r := bytes.NewReader(updated.Data)
			after := readRegistryTags(t, r)
			if r.Len() != 0 || len(after) != len(before) {
				t.Fatalf("Play Update Tags has %d registries, want %d, with %d trailing bytes", len(after), len(before), r.Len())
			}
			for registry, tags := range before {
				if !reflect.DeepEqual(after[registry], tags) {
					t.Errorf("reload changed the %s tag catalog", registry)
				}
			}

			if err := login.SetDeadline(time.Now().Add(15 * time.Second)); err != nil {
				t.Fatal(err)
			}
			if err := loginWriter.WritePacket(server.IDLoginAcknowledged, nil); err != nil {
				t.Fatal(err)
			}
			_, loginPrefix := scanConfigForKnownPacks(t, target.name, loginReader)
			if !slices.Equal(loginPrefix, configPrefix) {
				t.Fatalf("post-reload Configuration prefix %x, want %x", loginPrefix, configPrefix)
			}
			if err := config.SetDeadline(time.Now().Add(15 * time.Second)); err != nil {
				t.Fatal(err)
			}
			sendKnownPacks(t, configWriter, "26.2")
			if p, err := configReader.ReadPacket(); err != nil || p.ID != server.IDConfigRegistryData {
				t.Fatalf("post-reload Configuration yielded packet %#x, error %v", p.ID, err)
			}
		})
	}
}
