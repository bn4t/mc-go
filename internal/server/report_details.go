package server

import (
	"errors"
	"maps"
	"slices"
	"unicode/utf8"

	"mc-go/internal/protocol"
)

// SendClientReportDetails replaces the custom crash-report details of a
// named 26.2 client in initial Configuration or Play. An empty map clears
// the details. The result reports whether the packet was queued.
func (s *Server) SendClientReportDetails(name string, details map[string]string) (bool, error) {
	if len(details) > 32 {
		return false, errors.New("Java report details exceed 32 entries")
	}
	var body protocol.Buffer
	body.VarInt(int32(len(details)))
	for _, key := range slices.Sorted(maps.Keys(details)) {
		value := details[key]
		if !utf8.ValidString(key) || javaStringLength(key) > 128 {
			return false, errors.New("invalid Java report detail key")
		}
		if !utf8.ValidString(value) || javaStringLength(value) > 4096 {
			return false, errors.New("invalid Java report detail value")
		}
		body.String(key)
		body.String(value)
	}
	ids := LatestVersion().IDs
	var sent bool
	s.simulationAction(func() {
		if sess := s.findCommonSessionByName(name); sess != nil {
			sent = sess.writeCommon776(ids.ConfigReportDetails, ids.PlayCustomReportDetails, body.Bytes())
		}
	})
	return sent, nil
}
