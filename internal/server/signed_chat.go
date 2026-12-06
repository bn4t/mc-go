package server

import (
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"math"
	"slices"
	"time"

	"mc-go/internal/protocol"
)

const chatLastSeenSize = 20

type chatSignature [256]byte

type signedPlayerMessage struct {
	stamp     int64
	salt      int64
	index     int32
	signature *chatSignature
	lastSeen  []*chatSignature
}

type signedChatChain struct {
	nextIndex int32
	lastStamp int64
	broken    bool
}

func (chain *signedChatChain) verify(sender [16]byte, key *chatSessionKey, text string, msg *signedPlayerMessage) string {
	if msg.signature == nil {
		return chatMissingProfileKey
	}
	if key.ExpiresAt < time.Now().UnixMilli() {
		return "chat.disabled.expiredProfileKey"
	}
	if chain.broken {
		return "chat.disabled.chain_broken"
	}
	if msg.stamp < chain.lastStamp {
		chain.broken = true
		return "chat.disabled.out_of_order_chat"
	}
	var signed protocol.Buffer
	signed.Int(1)
	signed.UUID(sender)
	signed.UUID(key.UUID)
	signed.Int(chain.nextIndex)
	signed.Long(msg.salt)
	signed.Long(time.UnixMilli(msg.stamp).Unix())
	signed.Int(int32(len(text)))
	signed.Raw([]byte(text))
	signed.Int(int32(len(msg.lastSeen)))
	for _, seen := range msg.lastSeen {
		signed.Raw(seen[:])
	}
	digest := sha256.Sum256(signed.Bytes())
	if rsa.VerifyPKCS1v15(key.rsaKey, crypto.SHA256, digest[:], msg.signature[:]) != nil {
		chain.broken = true
		return "chat.disabled.invalid_signature"
	}
	msg.index = chain.nextIndex
	chain.lastStamp = msg.stamp
	if chain.nextIndex == math.MaxInt32 {
		chain.broken = true
	} else {
		chain.nextIndex++
	}
	return ""
}

type chatSeenEntry struct {
	signature    *chatSignature
	acknowledged bool
}

type chatDeliveryState struct {
	// The first twenty entries are the acknowledgement window. New
	// signatures follow it until the client advances the offset.
	tracked     []chatSeenEntry
	lastPending *chatSignature
	cache       []*chatSignature
}

func (state *chatDeliveryState) advance(offset int32) bool {
	if offset < 0 || int(offset) > max(0, len(state.tracked)-chatLastSeenSize) {
		return false
	}
	clear(state.tracked[:offset])
	state.tracked = state.tracked[offset:]
	return true
}

func (state *chatDeliveryState) acknowledge(ack chatAcknowledgement) ([]*chatSignature, bool) {
	if !state.advance(ack.offset) || ack.bits[2]&0xf0 != 0 {
		return nil, false
	}
	if len(state.tracked) == 0 {
		return nil, ack.bits == [3]byte{} && ack.checksum <= 1
	}
	var seen []*chatSignature
	checksum := byte(1)
	for index, entry := range state.tracked[:chatLastSeenSize] {
		if ack.bits[index/8]&(1<<(index%8)) != 0 {
			if entry.signature == nil {
				return nil, false
			}
			state.tracked[index].acknowledged = true
			seen = append(seen, entry.signature)
			hash := byte(1)
			for _, b := range entry.signature {
				hash = 31*hash + b
			}
			checksum = 31*checksum + hash
		} else {
			if entry.acknowledged {
				return nil, false
			}
			state.tracked[index] = chatSeenEntry{}
		}
	}
	if checksum == 0 {
		checksum = 1
	}
	return seen, ack.checksum == 0 || ack.checksum == checksum
}

func (state *chatDeliveryState) writeLastSeen(body *protocol.Buffer, seen []*chatSignature) {
	body.VarInt(int32(len(seen)))
	for _, signature := range seen {
		state.writePackedSignature(body, signature)
	}
}

func (state *chatDeliveryState) writePackedSignature(body *protocol.Buffer, signature *chatSignature) {
	index := slices.IndexFunc(state.cache, func(cached *chatSignature) bool {
		return cached == signature || *cached == *signature
	})
	body.VarInt(int32(index + 1))
	if index < 0 {
		body.Raw(signature[:])
	}
}

func (state *chatDeliveryState) record(msg *signedPlayerMessage) bool {
	const cacheCapacity = 128
	var ordered [cacheCapacity]*chatSignature
	next := ordered[:1]
	next[0] = msg.signature
	for i := len(msg.lastSeen) - 1; i >= 0; i-- {
		next = append(next, msg.lastSeen[i])
	}
	promoted := next[:len(next):len(next)]
	for _, previous := range state.cache {
		if len(next) == cacheCapacity {
			break
		}
		if !slices.ContainsFunc(promoted, func(signature *chatSignature) bool {
			return signature == previous || *signature == *previous
		}) {
			next = append(next, previous)
		}
	}
	state.cache = append(state.cache[:0], next...)

	if state.lastPending == nil || *msg.signature != *state.lastPending {
		if state.tracked == nil {
			state.tracked = make([]chatSeenEntry, chatLastSeenSize)
		}
		state.tracked = append(state.tracked, chatSeenEntry{signature: msg.signature})
		state.lastPending = msg.signature
	}
	return len(state.tracked) <= 4096
}
