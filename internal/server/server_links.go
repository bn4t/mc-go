package server

import (
	"errors"
	"unicode/utf8"

	"mc-go/internal/protocol"
)

// ServerLinkType is the label selected by a Server Links entry.
type ServerLinkType int32

const ServerLinkCustom ServerLinkType = -1

const (
	ServerLinkBugReport ServerLinkType = iota
	ServerLinkCommunityGuidelines
	ServerLinkSupport
	ServerLinkStatus
	ServerLinkFeedback
	ServerLinkCommunity
	ServerLinkWebsite
	ServerLinkForums
	ServerLinkNews
	ServerLinkAnnouncements
)

// ClientServerLink is an HTTP or HTTPS link listed by the client. A custom
// type uses Label as a text component, such as an NBT string or compound.
type ClientServerLink struct {
	Type  ServerLinkType
	Label any
	URL   string
}

// SetClientServerLinks replaces the links of a named 26.2 client in initial
// Configuration or Play. Passing an empty slice clears the list.
func (s *Server) SetClientServerLinks(name string, links []ClientServerLink) (bool, error) {
	if len(links) >= protocol.MaxPacketLen {
		return false, protocol.ErrPacketTooLarge
	}
	var body protocol.Buffer
	body.VarInt(int32(len(links)))
	for _, link := range links {
		if !utf8.ValidString(link.URL) || parseServerLink(link.URL) == "" {
			return false, errors.New("invalid Java server link URL")
		}
		switch {
		case link.Type == ServerLinkCustom:
			body.Bool(false)
			if err := writeClientTextComponent(&body, link.Label); err != nil {
				return false, err
			}
		case link.Type >= ServerLinkBugReport && link.Type <= ServerLinkAnnouncements:
			body.Bool(true)
			body.VarInt(int32(link.Type))
		default:
			return false, errors.New("invalid Java server link type")
		}
		writeJavaString(&body, link.URL)
		if body.Len() > protocol.MaxPacketLen-3 {
			return false, protocol.ErrPacketTooLarge
		}
	}
	ids := LatestVersion().IDs
	var sent bool
	s.simulationAction(func() {
		if sess := s.findCommonSessionByName(name); sess != nil {
			sent = sess.writeCommon776(ids.ConfigServerLinks, ids.PlayServerLinks, body.Bytes())
		}
	})
	return sent, nil
}
