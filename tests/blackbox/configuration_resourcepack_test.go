package blackbox

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

const (
	packPushID              = 0x09
	configDisconnectID      = 0x02
	resourcePackDeclined    = 1
	resourcePackDownloadErr = 2
	resourcePackAccepted    = 3
	resourcePackDownloaded  = 4
	resourcePackProbeURL    = "http://127.0.0.1:9/test-pack.zip"
	resourcePackProbeSHA1   = "0123456789abcdef0123456789abcdef01234567"
	resourcePackProbePrompt = "Parity resource pack😀"
	resourcePackDerivedID   = "4b3df414-a34b-3b3d-9bd4-14a7e82b2a6f"
)

func TestConfigurationResourcePackParity(t *testing.T) {
	for _, scenario := range []struct {
		name, required, id, prompt string
	}{
		{"optional", "false", "", "[]"},
		{"required", "true", "13572468-2468-1357-8abc-fedcba098765", `{"text":"Parity resource pack\\uD83D\\uDE00"}`},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			props := map[string]string{
				"resource-pack":         resourcePackProbeURL,
				"require-resource-pack": scenario.required, "resource-pack-id": scenario.id, "resource-pack-prompt": scenario.prompt,
			}
			wantID := scenario.id
			if wantID == "" {
				wantID = resourcePackDerivedID
				props["resource-pack-hash"] = resourcePackProbeSHA1
			} else {
				props["resource-pack-sha1"] = resourcePackProbeSHA1
			}
			var settings strings.Builder
			for key, value := range props {
				settings.WriteString(key + "=" + value + "\n")
			}
			tg := requireBlackboxCfg(t, props, blackboxProperties(t, settings.String()))
			defer tg.cleanup()
			for _, target := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
				t.Run(target.name, func(t *testing.T) {
					required := scenario.required == "true"
					probeConfigurationResourcePack(t, target.addr, "PackDecline", wantID, required, resourcePackDeclined)
					if required {
						probeConfigurationResourcePack(t, target.addr, "PackProgress", wantID, true, resourcePackDeclined, resourcePackAccepted, resourcePackDownloaded)
						probeConfigurationResourcePack(t, target.addr, "PackFailure", wantID, true, resourcePackDownloadErr)
					}
				})
			}
		})
	}
}

func probeConfigurationResourcePack(t *testing.T, addr, name, wantID string, required bool, status int32, progress ...int32) {
	t.Helper()
	c, pr, pw := loginStart(t, addr, name)
	defer c.Close()
	if err := c.SetDeadline(time.Now().Add(25 * time.Second)); err != nil {
		t.Fatal(err)
	}
	readLoginSuccess(t, pr, pw, addr)
	if err := pw.WritePacket(server.IDLoginAcknowledged, nil); err != nil {
		t.Fatal(err)
	}
	_, _ = scanConfigForKnownPacks(t, addr, pr)
	sendKnownPacks(t, pw, "26.2")
	var tags, registry bool
	var offer protocol.Packet
	for i := 0; i < 60 && offer.ID != packPushID; i++ {
		p, err := pr.ReadPacket()
		if err != nil {
			t.Fatal(err)
		}
		switch p.ID {
		case server.IDConfigRegistryData:
			registry = true
		case server.IDConfigUpdateTags:
			tags = true
		case packPushID:
			offer = p
		case server.IDConfigFinish:
			t.Fatal("Finish Configuration arrived before the configured resource pack")
		}
	}
	if offer.ID != packPushID || !registry || !tags {
		t.Fatalf("resource pack push %#x, registry data %t, tags %t", offer.ID, registry, tags)
	}
	r := bytes.NewReader(offer.Data)
	id, idErr := protocol.ReadUUID(r)
	url, urlErr := protocol.ReadString(r)
	hash, hashErr := protocol.ReadString(r)
	isRequired, requiredErr := protocol.ReadBool(r)
	hasPrompt, promptErr := protocol.ReadBool(r)
	if err := errors.Join(idErr, urlErr, hashErr, requiredErr, promptErr); err != nil {
		t.Fatal(err)
	}
	t.Logf("pack id=%s url=%s hash=%s required=%t prompt=%t", server.DashUUID(id), url, hash, isRequired, hasPrompt)
	if server.DashUUID(id) != wantID {
		t.Fatalf("pack ID = %s, want %s", server.DashUUID(id), wantID)
	}
	if url != resourcePackProbeURL || hash != resourcePackProbeSHA1 || isRequired != required || hasPrompt != required {
		t.Fatal("unexpected Resource Pack Push fields")
	}
	if hasPrompt {
		v, err := nbt.ReadUnnamed(r)
		if err != nil || v != resourcePackProbePrompt {
			t.Fatalf("resource pack prompt = %#v, error %v", v, err)
		}
	}
	if r.Len() != 0 {
		t.Fatalf("Resource Pack Push has %d trailing bytes", r.Len())
	}
	// Required decline after progress must still disconnect before Finish.
	for _, action := range append(progress, status) {
		var response protocol.Buffer
		response.UUID(id)
		response.VarInt(action)
		if err := pw.WritePacket(server.IDConfigResourcePack, response.Bytes()); err != nil {
			t.Fatal(err)
		}
	}
	p, err := pr.ReadPacket()
	if err != nil {
		t.Fatal(err)
	}
	if required && status == resourcePackDeclined {
		if p.ID != configDisconnectID {
			t.Fatalf("required decline packet ID = %#x, want Configuration Disconnect", p.ID)
		}
		r := bytes.NewReader(p.Data)
		v, err := nbt.ReadUnnamed(r)
		reason, _ := v.(map[string]any)
		if err != nil || reason["translate"] != "multiplayer.requiredTexturePrompt.disconnect" || r.Len() != 0 {
			t.Fatalf("required decline reason = %#v, trailing bytes %d, error %v", v, r.Len(), err)
		}
		if p, err := pr.ReadPacket(); !errors.Is(err, io.EOF) {
			t.Fatalf("after Configuration Disconnect got %#x, error %v, want EOF", p.ID, err)
		}
		return
	}
	if p.ID != server.IDConfigFinish || len(p.Data) != 0 {
		t.Fatalf("got Configuration packet %#x (%d bytes), want Finish", p.ID, len(p.Data))
	}
	if err := pw.WritePacket(server.IDConfigFinishAck, nil); err != nil {
		t.Fatal(err)
	}
	drainToJoinBlackbox(t, addr, pr)
}
