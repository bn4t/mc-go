// Package server embeds the Minecraft runtime and attaches protocol frontends.
// Java Edition protocols 775 and 776 share one canonical 776 game runtime.
// A 775 viewer is disconnected if required canonical content has no exact
// representation in that version. Configuration must precede Start or attachment.
package server

import core "mc-go/internal/server"

// Server owns the authoritative world, game clock, plugins and attached listeners.
// Closing a listener detaches that frontend; call Stop to release the runtime.
type Server = core.Server

func New(addr string) *Server { return core.New(addr) }

// JavaProfileSupport distinguishes admitted protocols from measured candidates.
type JavaProfileSupport = core.JavaProfileSupport

func JavaProfiles() []JavaProfileSupport { return core.JavaProfiles() }

// LoginCustomQuery describes a request and its reply callback during Login.
type LoginCustomQuery = core.LoginCustomQuery

// ClientResourcePack describes a resource pack offered to a client.
type ClientResourcePack = core.ClientResourcePack

// ClientServerLink describes a link shown in the client's server links list.
type ClientServerLink = core.ClientServerLink

// ClientMapUpdate, ClientMapDecoration and ClientMapPatch describe a map packet.
type ClientMapUpdate = core.ClientMapUpdate
type ClientMapDecoration = core.ClientMapDecoration
type ClientMapPatch = core.ClientMapPatch

// ChatCompletionAction selects how a packet updates the client's suggestions.
type ChatCompletionAction = core.ChatCompletionAction

const (
	ChatCompletionsAdd    = core.ChatCompletionsAdd
	ChatCompletionsRemove = core.ChatCompletionsRemove
	ChatCompletionsSet    = core.ChatCompletionsSet
)

// ServerLinkType identifies a built-in link label or a custom component.
type ServerLinkType = core.ServerLinkType

const (
	ServerLinkCustom              = core.ServerLinkCustom
	ServerLinkBugReport           = core.ServerLinkBugReport
	ServerLinkCommunityGuidelines = core.ServerLinkCommunityGuidelines
	ServerLinkSupport             = core.ServerLinkSupport
	ServerLinkStatus              = core.ServerLinkStatus
	ServerLinkFeedback            = core.ServerLinkFeedback
	ServerLinkCommunity           = core.ServerLinkCommunity
	ServerLinkWebsite             = core.ServerLinkWebsite
	ServerLinkForums              = core.ServerLinkForums
	ServerLinkNews                = core.ServerLinkNews
	ServerLinkAnnouncements       = core.ServerLinkAnnouncements
)
