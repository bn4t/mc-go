package server

import (
	"encoding/json"
	"math/rand/v2"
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

const (
	sampleLimit           = 12
	statusRefreshInterval = 5 * time.Second
)

type statusPlayerSnapshot struct {
	online int
	sample []statusSample
}

// refreshStatusPlayersOwned publishes an immutable view of the committed
// Java roster. The Status connection keeps the view it sees at handshake.
func (s *Server) refreshStatusPlayersOwned(now time.Time) {
	snapshot := &statusPlayerSnapshot{online: len(s.statusPlayers)}
	if !s.HideOnlinePlayers && snapshot.online != 0 {
		snapshot.sample = s.sampleStatusPlayersOwned()
	}
	s.statusListing.Store(snapshot)
	s.statusRefreshAt = now.Add(statusRefreshInterval)
}

func (s *Server) sampleStatusPlayersOwned() []statusSample {
	n := min(len(s.statusPlayers), sampleLimit)
	start := 0
	if extra := len(s.statusPlayers) - n; extra > 0 {
		start = rand.IntN(extra + 1)
	}
	out := make([]statusSample, n)
	for i, sess := range s.statusPlayers[start : start+n] {
		sess.infoMu.Lock()
		allow := sess.info.AllowServerListings
		sess.infoMu.Unlock()
		if !allow {
			out[i] = statusSample{Name: "Anonymous Player", ID: "00000000-0000-0000-0000-000000000000"}
			continue
		}
		profile := sess.playerRecord.profile()
		out[i] = statusSample{Name: profile.Name, ID: dashUUID(profile.UUID)}
	}
	rand.Shuffle(n, func(i, j int) { out[i], out[j] = out[j], out[i] })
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

func (s *Server) statusResponseFor(requested int32) statusResponse {
	var resp statusResponse
	version := LatestVersion()
	if selected, ok := NegotiateVersion(requested); ok {
		version = selected
	}
	resp.Version.Name = version.Name
	resp.Version.Protocol = int(version.Protocol)
	resp.Players.Max = s.MaxPlayers
	if snapshot := s.statusListing.Load(); snapshot != nil {
		resp.Players.Online = snapshot.online
		resp.Players.Sample = snapshot.sample
	}
	resp.Description = s.MOTD
	resp.Favicon = s.statusFavicon.uri
	return resp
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

func (s *Server) handleStatus(sess *Session, response statusResponse) {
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
			body, _ := json.Marshal(response)
			payload := encodeStatusJSON(body)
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
