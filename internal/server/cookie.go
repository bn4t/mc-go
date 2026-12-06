package server

import (
	"context"
	"errors"
	"net"
	"strings"

	"mc-go/internal/protocol"
)

const maxCookiePayload = 5120
const unexpectedCookieResponse = "multiplayer.disconnect.unexpected_query_response"

type cookieRequestResult struct {
	value   []byte
	present bool
	err     error
}

type loginCookieRequest struct {
	key     string
	receive func(name string, value []byte, present bool)
}

// SetLoginCookieRequest sets the optional cookie requested during 26.2 Login.
// The receiver runs on the connection goroutine before Login Success and may
// be called concurrently for different clients. A nil receiver disables it.
func (s *Server) SetLoginCookieRequest(key string, receive func(name string, value []byte, present bool)) error {
	if receive == nil {
		s.loginCookie.Store(nil)
		return nil
	}
	key, err := clientCookieKey(key)
	if err != nil {
		return err
	}
	s.loginCookie.Store(&loginCookieRequest{key: key, receive: receive})
	return nil
}

func (s *Server) requestLoginCookie(sess *Session, name string, request *loginCookieRequest) bool {
	var body protocol.Buffer
	body.String(request.key)
	if err := sess.write(sess.ids().LoginCookieRequest, body.Bytes()); err != nil {
		return false
	}
	packet, err := sess.pr.ReadPacket()
	if err != nil || packet.ID != IDLoginCookieResponse {
		if err == nil {
			s.rejectInvalidLoginPacket(sess, packet, IDLoginCookieResponse)
		}
		return false
	}
	key, result, extra := parseCookieResponse(packet.Data)
	if extra != 0 {
		s.rejectLoginCookieBody(sess, extra)
		return false
	}
	key, err = clientCookieKey(key)
	if err != nil || key != request.key {
		s.rejectLoginCookieBody(sess, 0)
		return false
	}
	request.receive(name, result.value, result.present)
	return true
}

func clientCookieKey(key string) (string, error) {
	if strings.HasPrefix(key, ":") {
		key = "minecraft" + key
	} else {
		key = normalizeID(key)
	}
	if len(key) > protocol.MaxStringLen || !validJavaIdentifier(key) {
		return "", errors.New("invalid Java cookie key")
	}
	return key, nil
}

// StoreClientCookie sends a cookie to a named 26.2 client during initial
// Configuration or Play. The result reports whether the packet was queued.
func (s *Server) StoreClientCookie(name, key string, value []byte) (bool, error) {
	key, err := clientCookieKey(key)
	if err != nil {
		return false, err
	}
	if len(value) > maxCookiePayload {
		return false, errors.New("Java cookie value exceeds 5120 bytes")
	}
	var body protocol.Buffer
	body.String(key)
	body.VarInt(int32(len(value)))
	body.Raw(value)
	ids := LatestVersion().IDs
	var sent bool
	s.simulationAction(func() {
		if sess := s.findCommonSessionByName(name); sess != nil {
			sent = sess.writeCommon776(ids.ConfigStoreCookie, ids.PlayStoreCookie, body.Bytes())
		}
	})
	return sent, nil
}

// RequestClientCookie retrieves one cookie from a named 26.2 connection in
// initial Configuration or Play. A missing cookie returns present=false.
// This call waits outside simulation ownership and reports cancellation,
// connection closure or the end of the request's protocol phase.
func (s *Server) RequestClientCookie(ctx context.Context, name, key string) (value []byte, present bool, err error) {
	key, err = clientCookieKey(key)
	if err != nil {
		return nil, false, err
	}
	var body protocol.Buffer
	body.String(key)
	ids := LatestVersion().IDs
	var sess *Session
	var reply chan cookieRequestResult
	s.simulationAction(func() {
		if err = ctx.Err(); err != nil {
			return
		}
		sess = s.findCommonSessionByName(name)
		if sess == nil {
			err = net.ErrClosed
			return
		}
		sess.cookieMu.Lock()
		defer sess.cookieMu.Unlock()
		if sess.cookieRequests[key] != nil || (sess.cookieRequest != nil && sess.cookieRequest.key == key) {
			err = errors.New("cookie request for this key is already pending")
			return
		}
		limit := sess.outPacketLimit
		if limit <= 0 {
			limit = defaultOutboundPackets
		}
		if len(sess.cookieRequests) >= limit {
			err = ErrOutboundLimit
			return
		}
		if !sess.writeCommon776(ids.ConfigCookieRequest, ids.PlayCookieRequest, body.Bytes()) {
			err = errors.New("cannot send a cookie request in this protocol phase")
			return
		}
		reply = make(chan cookieRequestResult, 1)
		if sess.cookieRequests == nil {
			sess.cookieRequests = make(map[string]chan cookieRequestResult)
		}
		sess.cookieRequests[key] = reply
	})
	if err != nil {
		return nil, false, err
	}
	select {
	case result := <-reply:
		return result.value, result.present, result.err
	case <-ctx.Done():
		// Keep this key reserved until its wire reply or the phase ends.
		return nil, false, ctx.Err()
	case <-sess.done:
		return nil, false, net.ErrClosed
	}
}

// parseCookieResponse returns the trailing byte count, or -1 on a decode failure.
func parseCookieResponse(data []byte) (key string, result cookieRequestResult, extra int) {
	r := protocol.NewPacketReader(data)
	key, err := readJavaString(r, protocol.MaxStringLen)
	if err != nil || !validJavaIdentifier(key) {
		return "", result, -1
	}
	present, err := r.Byte()
	if err != nil {
		return "", result, -1
	}
	if present != 0 {
		size, err := r.VarInt()
		if err != nil || size < 0 || size > maxCookiePayload {
			return "", result, -1
		}
		result.value, err = r.Read(int(size))
		if err != nil {
			return "", result, -1
		}
		result.present = true
	}
	return key, result, r.Remaining()
}

func (sess *Session) acceptCookieResponse(data []byte, state string) (component, bool) {
	key, result, extra := parseCookieResponse(data)
	if extra != 0 {
		detail := javaPacketDecodeDetail(state, "cookie_response", "ServerboundCookieResponsePacket", extra)
		return translatable("disconnect.genericReason", "Internal Exception: "+detail), false
	}
	key, err := clientCookieKey(key)
	if err != nil {
		return translatable(unexpectedCookieResponse), false
	}
	sess.cookieMu.Lock()
	defer sess.cookieMu.Unlock()
	reply := sess.cookieRequests[key]
	if reply == nil {
		return translatable(unexpectedCookieResponse), false
	}
	delete(sess.cookieRequests, key)
	reply <- result
	return component{}, true
}

func (sess *Session) endCookieRequests() {
	sess.cookieMu.Lock()
	defer sess.cookieMu.Unlock()
	if len(sess.cookieRequests) == 0 {
		return
	}
	result := cookieRequestResult{err: errors.New("cookie request phase ended before the reply")}
	for _, reply := range sess.cookieRequests {
		reply <- result
	}
	clear(sess.cookieRequests)
}

func (s *Server) rejectLoginCookieResponse(sess *Session, packet protocol.Packet) bool {
	if packet.ID != IDLoginCookieResponse {
		return false
	}
	_, _, extra := parseCookieResponse(packet.Data)
	s.rejectLoginCookieBody(sess, extra)
	return true
}

func (s *Server) rejectLoginCookieBody(sess *Session, extra int) {
	if extra == 0 {
		s.sendLoginDisconnect(sess, `{"translate":"`+unexpectedCookieResponse+`"}`)
		return
	}
	s.sendLoginPacketDecodeError(sess, "cookie_response", "ServerboundCookieResponsePacket", extra)
}
