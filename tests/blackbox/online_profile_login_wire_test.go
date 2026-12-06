package blackbox

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"testing"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestOnlineProfileLoginOutcomesParity(t *testing.T) {
	const rejected = "multiplayer.disconnect.unverified_username"
	const unavailable = "multiplayer.disconnect.authservers_down"
	for _, prevent := range []bool{false, true} {
		t.Run("prevent_proxy_"+strconv.FormatBool(prevent), func(t *testing.T) {
			lookups := make(chan url.Values, 16)
			fixture := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/session/minecraft/hasJoined" {
					http.NotFound(w, r)
					return
				}
				lookups <- r.URL.Query()
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Query().Get("username") {
				case "SecureWire":
					_, _ = w.Write([]byte(`{"id":"0000000000000000000000000000002d","name":"secureWIRE","properties":[]}`))
				case "AuthDown":
					w.WriteHeader(http.StatusServiceUnavailable)
					_, _ = w.Write([]byte(`{"error":"ServiceUnavailable"}`))
				case "AuthRateLimit":
					w.WriteHeader(http.StatusTooManyRequests)
					_, _ = w.Write([]byte(`{"error":"RateLimited"}`))
				case "AuthForbidden":
					w.WriteHeader(http.StatusServiceUnavailable)
					_, _ = w.Write([]byte(`{"error":"ForbiddenOperationException"}`))
				case "AuthNoBody":
					conn, _, err := http.NewResponseController(w).Hijack()
					if err == nil {
						_ = conn.Close()
					}
				default:
					w.WriteHeader(http.StatusNoContent)
				}
			}))
			t.Cleanup(fixture.Close)
			t.Setenv("JAVA_TOOL_OPTIONS", "-Dminecraft.api.session.host="+fixture.URL+" -Dminecraft.api.services.host="+fixture.URL+" -Dminecraft.api.profiles.host="+fixture.URL)
			targets := requireBlackboxCfg(t, map[string]string{
				"online-mode": "true", "enforce-secure-profile": "false", "prevent-proxy-connections": strconv.FormatBool(prevent),
			}, func(s *server.Server) {
				s.OnlineMode, s.EnforceSecureProfile, s.PreventProxyConnections = true, false, prevent
				s.HasJoinedURL = fixture.URL + "/session/minecraft/hasJoined?fixture=retained&ip=discarded"
			})
			defer targets.cleanup()
			for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
				t.Run(target.name, func(t *testing.T) {
					cases := []struct{ username, reason string }{{"SecureWire", ""}}
					if prevent {
						cases = append(cases, []struct{ username, reason string }{
							{"SessionRejected", rejected}, {"AuthDown", unavailable}, {"AuthRateLimit", rejected},
							{"AuthForbidden", rejected}, {"AuthNoBody", unavailable},
						}...)
					}
					for _, tc := range cases {
						t.Run(tc.username, func(t *testing.T) {
							// Authlib can retry a request whose connection closes
							// early. Clear any completed retry from the last case.
							for len(lookups) != 0 {
								<-lookups
							}
							_, _, _, packet := openProfileLogin(t, target.addr, tc.username, true)
							var query url.Values
							select {
							case query = <-lookups:
							default:
								t.Fatal("missing hasJoined lookup")
							}
							if query.Get("username") != tc.username || query.Get("serverId") == "" ||
								(prevent && query.Get("ip") != "127.0.0.1") || (!prevent && query.Has("ip")) {
								t.Fatalf("unexpected hasJoined query %v", query)
							}
							if target.name == "mc-go" && query.Get("fixture") != "retained" {
								t.Fatalf("hasJoined query lost the endpoint parameter: %v", query)
							}
							r := protocol.NewPacketReader(packet.Data)
							if tc.reason == "" {
								if packet.ID != server.IDLoginSuccess {
									t.Fatalf("want Login Success, got %#x %x", packet.ID, packet.Data)
								}
								uuid, uuidErr := r.UUID()
								name, nameErr := r.String()
								if uuidErr != nil || nameErr != nil || uuid != ([16]byte{15: 45}) || name != tc.username {
									t.Fatalf("Login Success profile = %x %q, errors %v %v", uuid, name, uuidErr, nameErr)
								}
								return
							}
							var reason struct{ Translate string }
							body, err := r.String()
							if packet.ID != server.IDLoginDisconnect || err != nil || r.Remaining() != 0 ||
								json.Unmarshal([]byte(body), &reason) != nil || reason.Translate != tc.reason {
								t.Fatalf("want encrypted Login Disconnect %q, got %#x %q", tc.reason, packet.ID, body)
							}
						})
					}
				})
			}
		})
	}
}
