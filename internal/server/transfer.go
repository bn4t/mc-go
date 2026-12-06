package server

import (
	"errors"
	"unicode/utf8"

	"mc-go/internal/protocol"
)

func transferBody(host string, port int32) []byte {
	var body protocol.Buffer
	writeJavaString(&body, host)
	body.VarInt(port)
	return body.Bytes()
}

// TransferClient asks a named 26.2 client in initial Configuration or Play
// to connect to the specified server. The result reports whether the
// Transfer packet was queued.
func (s *Server) TransferClient(name, host string, port int32) (bool, error) {
	if host == "" || !utf8.ValidString(host) || javaStringLength(host) > protocol.MaxStringLen {
		return false, errors.New("invalid Java transfer host")
	}
	if port < 1 || port > 65535 {
		return false, errors.New("Java transfer port must be 1 through 65535")
	}
	body := transferBody(host, port)
	ids := LatestVersion().IDs
	var sent bool
	s.simulationAction(func() {
		if sess := s.findCommonSessionByName(name); sess != nil {
			sent = sess.writeCommon776(ids.ConfigTransfer, ids.PlayTransfer, body)
		}
	})
	return sent, nil
}
