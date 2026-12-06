package server

import (
	"net"

	"mc-go/api/player"
	"mc-go/internal/protocol"
)

// StoreHeldJavaCookie queues client-side bytes for a 26.2 connection held in
// Configuration by BeginJavaReconfiguration. Success means queue admission.
// Call from outside synchronous simulation hooks.
func (s *Server) StoreHeldJavaCookie(uuid [16]byte, key string, data []byte) error {
	body, err := encodeJavaCookieStore(key, data)
	if err != nil {
		return err
	}
	return s.withOpenJavaConfigurationHold(uuid, func(sess *Session, _ *playReconfiguration) error {
		return sess.write(sess.ids().ConfigStoreCookie, body)
	})
}

// RequestHeldJavaCookie queues one cookie request on a 26.2 Configuration
// hold. The channel delivers one result and closes. Call and wait outside
// synchronous simulation hooks.
func (s *Server) RequestHeldJavaCookie(uuid [16]byte, key string) (<-chan JavaCookieResult, error) {
	key, err := javaCookieKey(key)
	if err != nil {
		return nil, err
	}
	var body protocol.Buffer
	body.String(key)
	var result <-chan JavaCookieResult
	err = s.withOpenJavaConfigurationHold(uuid, func(sess *Session, reentry *playReconfiguration) error {
		if reentry.cookieRequest != nil {
			return player.ErrBusy
		}
		out := make(chan JavaCookieResult, 1)
		reentry.cookieRequest = &javaCookieRequest{key: key, result: out}
		if err := sess.write(sess.ids().ConfigCookieRequest, body.Bytes()); err != nil {
			reentry.cookieRequest = nil
			return err
		}
		result = out
		return nil
	})
	return result, err
}

func (s *Server) withOpenJavaConfigurationHold(uuid [16]byte, action func(*Session, *playReconfiguration) error) error {
	err := net.ErrClosed
	s.simulationAction(func() {
		sess, reentry := s.heldJavaConfigurationOwned(uuid)
		if reentry == nil {
			return
		}
		reentry.mu.Lock()
		defer reentry.mu.Unlock()
		if !reentry.returning && !reentry.closed {
			err = action(sess, reentry)
		}
	})
	return err
}

func (reentry *playReconfiguration) acceptCookieResponse(body []byte) bool {
	reentry.mu.Lock()
	defer reentry.mu.Unlock()
	if request := reentry.cookieRequest; request != nil {
		if result, ok := decodeJavaCookieResponse(request.key, body); ok {
			reentry.cookieRequest = nil
			request.complete(result)
		}
		return true
	}
	return false
}

func (reentry *playReconfiguration) closeCookies() {
	reentry.mu.Lock()
	defer reentry.mu.Unlock()
	reentry.closed = true
	if request := reentry.cookieRequest; request != nil {
		reentry.cookieRequest = nil
		request.complete(JavaCookieResult{Err: net.ErrClosed})
	}
}
