package server

import (
	"testing"

	"mc-go/internal/protocol"
)

func TestResourcePackDefaultIDAndLegacyHash(t *testing.T) {
	const url = "https://example.invalid/pack.zip"
	body := resourcePackSettings{url: url, legacyHash: "0123456789012345678901234567890123456789"}.pushBody()
	reader := protocol.NewPacketReader(body)
	id, err := reader.UUID()
	if err != nil || dashUUID(id) != "f2dfd86d-3bee-3650-9f80-4317b330dccc" {
		t.Fatalf("unexpected URL-derived resource pack ID: %x, %v", id, err)
	}
	gotURL, err := reader.String()
	if err != nil || gotURL != url {
		t.Fatalf("resource pack URL = %q, %v", gotURL, err)
	}
	hash, err := reader.String()
	if err != nil || hash != "0123456789012345678901234567890123456789" {
		t.Fatalf("resource pack legacy hash = %q, %v", hash, err)
	}
	flags, err := reader.Read(2)
	if err != nil || flags[0] != 0 || flags[1] != 0 || reader.Remaining() != 0 {
		t.Fatalf("unexpected optional resource pack fields: %x, %v", flags, err)
	}
}
