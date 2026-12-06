package server

import (
	"errors"
	"fmt"
	"io/fs"
	"net"

	"mc-go/api/player"
	"mc-go/internal/protocol"
)

const maxJavaCookieBytes = 5 * 1024

// JavaCookieResult contains a client's response or a terminal session error.
// Present distinguishes a stored empty cookie from a missing cookie.
type JavaCookieResult struct {
	Present bool
	Data    []byte
	Err     error
}

type javaCookieRequest struct {
	key    string
	result chan JavaCookieResult
}

func (request *javaCookieRequest) complete(result JavaCookieResult) {
	request.result <- result
	close(request.result)
}

func javaCookieKey(raw string) (string, error) {
	key, ok := jigsawIdentifier(raw)
	if !ok || len(key) > protocol.MaxStringLen {
		return "", fmt.Errorf("%w: Java cookie key", fs.ErrInvalid)
	}
	return key, nil
}

func encodeJavaCookieStore(key string, data []byte) ([]byte, error) {
	key, err := javaCookieKey(key)
	if err != nil {
		return nil, err
	}
	if len(data) > maxJavaCookieBytes {
		return nil, fmt.Errorf("%w: Java cookie exceeds %d bytes", fs.ErrInvalid, maxJavaCookieBytes)
	}
	var body protocol.Buffer
	body.String(key)
	body.VarInt(int32(len(data)))
	body.Raw(data)
	return body.Bytes(), nil
}

func (s *Server) javaCookieSessionOwned(name string) (*Session, error) {
	p := s.findPlayerByNameOwned(name)
	if p == nil || s.ShuttingDown() {
		return nil, net.ErrClosed
	}
	sess := p.java
	if sess == nil || sess.ver.Protocol != ProtocolVersion {
		return nil, errors.ErrUnsupported
	}
	if sess.gone() || !sess.spawned.Load() || sess.state.Load() != StatePlay {
		return nil, net.ErrClosed
	}
	return sess, nil
}

// StoreJavaCookie queues a client-side cookie of up to 5120 bytes for an
// admitted 26.2 Play connection. Success means admission to the outbound queue.
// Call from outside synchronous simulation hooks.
func (s *Server) StoreJavaCookie(name, key string, data []byte) error {
	body, err := encodeJavaCookieStore(key, data)
	if err != nil {
		return err
	}
	s.simulationAction(func() {
		var sess *Session
		sess, err = s.javaCookieSessionOwned(name)
		if err == nil {
			err = sess.writePlayOnly(sess.ids().PlayStoreCookie, body)
		}
	})
	return err
}

// RequestJavaCookie queues a request for an admitted 26.2 Play connection.
// Its buffered channel delivers one result and then closes. A pending request
// reserves the connection's request slot until a response or the end of Play.
// Call and wait for the result outside synchronous simulation hooks.
func (s *Server) RequestJavaCookie(name, key string) (<-chan JavaCookieResult, error) {
	key, err := javaCookieKey(key)
	if err != nil {
		return nil, err
	}
	var body protocol.Buffer
	body.String(key)
	var result <-chan JavaCookieResult
	s.simulationAction(func() {
		var sess *Session
		sess, err = s.javaCookieSessionOwned(name)
		if err != nil {
			return
		}
		sess.cookieMu.Lock()
		duplicate := sess.cookieRequests[key] != nil
		sess.cookieMu.Unlock()
		if sess.cookieRequest != nil || duplicate {
			err = player.ErrBusy
			return
		}
		out := make(chan JavaCookieResult, 1)
		sess.cookieRequest = &javaCookieRequest{key: key, result: out}
		if err = sess.writePlayOnly(sess.ids().PlayCookieRequest, body.Bytes()); err != nil {
			sess.cookieRequest = nil
			return
		}
		result = out
	})
	return result, err
}

func (sess *Session) finishJavaCookieRequestOwned(result JavaCookieResult) {
	request := sess.cookieRequest
	if request == nil {
		return
	}
	sess.cookieRequest = nil
	request.complete(result)
}

func (s *Server) handleCookieResponse(sess *Session, p protocol.Packet) {
	if request := sess.cookieRequest; request != nil {
		if result, ok := decodeJavaCookieResponse(request.key, p.Data); ok {
			sess.finishJavaCookieRequestOwned(result)
			return
		}
	}
	if sess.ver.Protocol == ProtocolVersion {
		if reason, ok := sess.acceptCookieResponse(p.Data, PacketStatePlay); !ok {
			s.disconnectWithComponent(sess, reason)
		}
	}
}

func decodeJavaCookieResponse(wantKey string, body []byte) (JavaCookieResult, bool) {
	r := protocol.NewPacketReader(body)
	key, err := r.String()
	if err != nil || key != wantKey {
		return JavaCookieResult{}, false
	}
	present, err := r.Bool()
	if err != nil {
		return JavaCookieResult{}, false
	}
	if !present {
		return JavaCookieResult{}, r.Remaining() == 0
	}
	size, err := r.VarInt()
	if err != nil || size < 0 || size > maxJavaCookieBytes || int(size) != r.Remaining() {
		return JavaCookieResult{}, false
	}
	data, err := r.Read(int(size))
	if err != nil {
		return JavaCookieResult{}, false
	}
	return JavaCookieResult{Present: true, Data: data}, true
}
