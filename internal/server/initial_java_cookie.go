package server

import (
	"context"
	"errors"
	"io"
	"net"
	"time"

	"mc-go/api/player"
	"mc-go/internal/protocol"
)

// InitialJavaCookiePlan requests one key. A non-nil Store queues its bytes
// before the request, including a present empty value when Store is empty.
type InitialJavaCookiePlan struct {
	Key   string
	Store []byte
}

// InitialJavaCookieSelector chooses a cookie exchange for one admission after
// its Configuration tasks. Return promptly and wait for the result outside
// the selector. A nil plan skips the exchange and closes the result channel.
// A selected exchange delivers one buffered result and then closes the channel.
type InitialJavaCookieSelector func(player.Profile, player.ID, <-chan JavaCookieResult) *InitialJavaCookiePlan

func (s *Server) configureInitialJavaCookie(sess *Session, keepAlive *configurationKeepAlive) bool {
	selector := s.SelectInitialJavaCookie
	if selector == nil || sess.ver.Protocol != ProtocolVersion {
		return true
	}
	receipt := make(chan JavaCookieResult, 1)
	defer close(receipt)
	plan := selector(sess.playerRecord.profile(), sess.ID(), receipt)
	if plan == nil {
		return true
	}
	key, err := javaCookieKey(plan.Key)
	if err != nil {
		receipt <- JavaCookieResult{Err: err}
		return true
	}
	var store []byte
	if plan.Store != nil {
		store, err = encodeJavaCookieStore(key, plan.Store)
		if err != nil {
			receipt <- JavaCookieResult{Err: err}
			return true
		}
	}
	result := sess.exchangeInitialJavaCookie(key, store, keepAlive)
	receipt <- result
	if errors.Is(result.Err, context.DeadlineExceeded) {
		sess.sendConfigurationDisconnect(translatable("disconnect.timeout"))
	}
	return result.Err == nil
}

func (sess *Session) exchangeInitialJavaCookie(key string, store []byte, keepAlive *configurationKeepAlive) JavaCookieResult {
	limit := time.Now().Add(keepAlive.timeout)
	if store != nil {
		if err := sess.write(sess.ids().ConfigStoreCookie, store); err != nil {
			return JavaCookieResult{Err: err}
		}
	}
	var request protocol.Buffer
	request.String(key)
	if err := sess.write(sess.ids().ConfigCookieRequest, request.Bytes()); err != nil {
		return JavaCookieResult{Err: err}
	}
	for {
		packet, err := sess.readConfigurationUntilDeadline(sess.ids().ConfigCookieResponse, keepAlive, limit)
		if err != nil {
			if errors.Is(err, io.EOF) {
				err = net.ErrClosed
			}
			return JavaCookieResult{Err: err}
		}
		if result, ok := decodeJavaCookieResponse(key, packet.Data); ok {
			return result
		}
	}
}
