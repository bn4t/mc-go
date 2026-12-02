package server

import (
	"encoding/json"
	"strings"
	"testing"

	"mc-go/internal/protocol"
)

func TestStatusOmitsIconThatWouldOverflowString(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	s.statusFavicon = statusIconPrefix + strings.Repeat("A", protocol.MaxStringLen-len(statusIconPrefix))
	body := s.buildStatusJSON()
	if len(body) > protocol.MaxStringLen {
		t.Fatalf("status length = %d", len(body))
	}
	var response statusResponse
	if err := json.Unmarshal([]byte(body), &response); err != nil {
		t.Fatal(err)
	}
	if response.Favicon != "" || response.Description != s.MOTD || response.Version.Protocol != ProtocolVersion {
		t.Fatal("status did not retain its ordinary fields after omitting the oversized icon")
	}
}
