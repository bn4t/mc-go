package server

import (
	"encoding/json"
	"time"
	"unicode/utf16"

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
	Description string `json:"description"`
	Favicon     string `json:"favicon,omitempty"`
}

// sampleLimit matches vanilla's cap on the status player sample.
const sampleLimit = 12

// onlineSample lists up to 12 players and anonymizes players who have
// not allowed server listings through Client Information.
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
		allow := sess.info.AllowServerListings
		sess.infoMu.Unlock()
		if !allow {
			out = append(out, statusSample{Name: "Anonymous Player", ID: "00000000-0000-0000-0000-000000000000"})
			return true
		}
		out = append(out, statusSample{Name: name, ID: dashUUID(sess.getUUID())})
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

func (s *Server) buildStatusJSONFor(requested int32) []byte {
	var resp statusResponse
	version := LatestVersion()
	if selected, ok := NegotiateVersion(requested); ok {
		version = selected
	}
	resp.Version.Name = version.Name
	resp.Version.Protocol = int(version.Protocol)
	resp.Players.Max = s.MaxPlayers
	resp.Players.Online = s.OnlineCount()
	if !s.HideOnlinePlayers {
		resp.Players.Sample = s.onlineSample()
	}
	resp.Description = s.MOTD
	resp.Favicon = s.statusFavicon.uri
	b, _ := json.Marshal(resp)
	return b
}

func encodeStatusJSON(body []byte) []byte {
	// The JSON is valid UTF-8. Count UTF-16 units only when the byte
	// length alone does not establish that it fits.
	if len(body) > protocol.MaxStringLen {
		units := 0
		for _, ch := range string(body) {
			units += utf16.RuneLen(ch)
			if units > protocol.MaxStringLen {
				return nil
			}
		}
	}
	size := int32(len(body))
	payload := make([]byte, 0, protocol.VarIntLen(size)+len(body))
	payload = protocol.AppendVarInt(payload, size)
	return append(payload, body...)
}

func (s *Server) handleStatus(sess *Session) {
	// A terminating packet can arrive in the same read burst as a
	// valid status request. Finish any response already queued.
	defer sess.flush(2 * time.Second)
	sentStatus := false
	for {
		p, err := sess.pr.ReadPacket()
		if err != nil {
			return
		}
		switch p.ID {
		case IDStatusRequest:
			if sentStatus || len(p.Data) != 0 || s.statusFavicon.tooLarge {
				return
			}
			payload := encodeStatusJSON(s.buildStatusJSONFor(sess.clientProto.Load()))
			if payload == nil {
				return
			}
			if err := sess.write(IDStatusResponse, payload); err != nil {
				return
			}
			sentStatus = true
		case IDPingRequest:
			if len(p.Data) != 8 {
				return
			}
			_ = sess.write(IDPongResponse, p.Data)
			return // vanilla closes after pong
		default:
			return
		}
	}
}
