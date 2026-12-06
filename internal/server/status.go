package server

import (
	"encoding/json"
	"time"

	"mc-go/internal/protocol"
)

type statusSample struct {
	Name string `json:"name"`
	ID   string `json:"id"`
}

type statusResponse struct {
	Version struct {
		Name     string `json:"name"`
		Protocol int    `json:"protocol"`
	} `json:"version"`
	Players struct {
		Max    int            `json:"max"`
		Online int            `json:"online"`
		Sample []statusSample `json:"sample,omitempty"`
	} `json:"players"`
	Description        map[string]string `json:"description"`
	Favicon            string            `json:"favicon,omitempty"`
	EnforcesSecureChat bool              `json:"enforcesSecureChat,omitempty"`
}

// sampleLimit matches vanilla's cap on the status player sample.
const sampleLimit = 12

// onlineSample lists up to 12 logged-in players, substituting an
// anonymous profile for players who have not opted into listings.
func (s *Server) onlineSample() []statusSample {
	var out []statusSample
	s.sessions.Range(func(_, v any) bool {
		sess := v.(*Session)
		if len(out) >= sampleLimit || sess.state.Load() != StatePlay {
			return len(out) < sampleLimit
		}
		name := sess.getName()
		if name == "" {
			return true
		}
		sess.infoMu.Lock()
		allowListing := sess.info.AllowServerListing
		sess.infoMu.Unlock()
		if allowListing {
			out = append(out, statusSample{Name: name, ID: dashUUID(sess.getUUID())})
		} else {
			out = append(out, statusSample{Name: "Anonymous Player", ID: dashUUID([16]byte{})})
		}
		return true
	})
	return out
}

// dashUUID renders a UUID in dashed form.
// DashUUID renders a UUID in vanilla's dashed string form. Exported so
// blackbox tests can build ops.json entries.
func DashUUID(u [16]byte) string { return dashUUID(u) }

func dashUUID(u [16]byte) string {
	const hexDigits = "0123456789abcdef"
	var out [36]byte
	j := 0
	for i, b := range u {
		if i == 4 || i == 6 || i == 8 || i == 10 {
			out[j] = '-'
			j++
		}
		out[j] = hexDigits[b>>4]
		out[j+1] = hexDigits[b&0x0F]
		j += 2
	}
	return string(out[:])
}

func (s *Server) buildStatusJSON() string {
	return s.buildStatusJSONFor(ProtocolVersion)
}

func (s *Server) buildStatusJSONFor(requested int32) string {
	var resp statusResponse
	version := LatestVersion()
	if selected, ok := NegotiateVersion(requested); ok {
		version = selected
	}
	if s.secureProfilesConfigured(version.Protocol) {
		s.profileCertificateKeys()
	}
	resp.Version.Name = version.Name
	resp.Version.Protocol = int(version.Protocol)
	resp.Players.Max = s.MaxPlayers
	resp.Players.Online = s.OnlineCount()
	if !s.HideOnlinePlayers {
		resp.Players.Sample = s.onlineSample()
	}
	resp.Description = map[string]string{"text": s.MOTD}
	resp.Favicon = s.serverIconURL
	resp.EnforcesSecureChat = s.secureProfilesRequired(version.Protocol)
	b, _ := json.Marshal(resp)
	if resp.Favicon != "" && javaStringLength(string(b)) > protocol.MaxStringLen {
		resp.Favicon = ""
		b, _ = json.Marshal(resp)
	}
	return string(b)
}

func (s *Server) handleStatus(sess *Session) {
	sentStatus := false
	for {
		p, err := sess.pr.ReadPacket()
		if err != nil {
			return
		}
		switch p.ID {
		case IDStatusRequest:
			if sentStatus || len(p.Data) != 0 {
				return
			}
			var b protocol.Buffer
			status := s.buildStatusJSONFor(sess.clientProto.Load())
			if javaStringLength(status) > protocol.MaxStringLen {
				return
			}
			writeJavaString(&b, status)
			if err := sess.write(IDStatusResponse, b.Bytes()); err != nil {
				return
			}
			sentStatus = true
		case IDPingRequest:
			r := protocol.NewPacketReader(p.Data)
			payload, err := r.Long()
			if err != nil || r.Remaining() != 0 {
				return
			}
			var b protocol.Buffer
			b.Long(payload)
			_ = sess.write(IDPongResponse, b.Bytes())
			sess.flush(2 * time.Second)
			return // vanilla closes after pong
		default:
			return
		}
	}
}
