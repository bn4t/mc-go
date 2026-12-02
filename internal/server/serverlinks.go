package server

import (
	"log"
	"net/netip"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"mc-go/internal/protocol"
)

// serverLinks stores the Configuration body once for all sessions. A valid
// setting with no body records an encoding failure at the Java string limit.
type serverLinks struct {
	body []byte
}

func loadServerLinks(value string) *serverLinks {
	if value == "" {
		return nil
	}
	if !validBugReportLink(value) {
		log.Print("Ignoring invalid bug-report-link in server.properties")
		return nil
	}
	uri := protocol.EncodeJavaString([]byte(value))
	if uri == nil {
		return &serverLinks{}
	}
	var b protocol.Buffer
	b.VarInt(1)
	b.Bool(true) // built-in label
	b.VarInt(0)  // bug report
	b.Raw(uri)
	return &serverLinks{body: b.Bytes()}
}

// The Java URI syntax permits opaque HTTP URIs and registry-based authorities.
// Check the components without resolving, normalizing or fetching the link.
func validBugReportLink(value string) bool {
	scheme, body, _ := strings.Cut(value, ":")
	switch strings.ToLower(scheme) {
	case "http", "https":
	default:
		return false
	}
	if !utf8.ValidString(body) {
		return false
	}
	const reserved = ";/?:@&=+$,[]"
	specific, fragment, hasFragment := strings.Cut(body, "#")
	if specific == "" || !validURIPart(fragment, reserved) {
		return false
	}
	if specific[0] != '/' {
		return validURIPart(specific, reserved)
	}
	path, query, hasQuery := strings.Cut(specific, "?")
	if strings.HasPrefix(path, "//") {
		authority, remainder, hasPath := strings.Cut(path[2:], "/")
		if authority == "" && !hasPath && !hasQuery && !hasFragment {
			return false
		}
		if !validURIAuthority(authority) {
			return false
		}
		path = remainder
	}
	return validURIPart(path, ";/:@&=+$,") && validURIPart(query, reserved)
}

func validURIAuthority(authority string) bool {
	if !strings.ContainsAny(authority, "[]") {
		return validURIPart(authority, ";:@&=+$,")
	}
	host := authority
	if user, rest, hasUser := strings.Cut(authority, "@"); hasUser {
		if !validURIPart(user, ";:&=+$,") {
			return false
		}
		host = rest
	}
	if !strings.HasPrefix(host, "[") {
		return false
	}
	address, suffix, closed := strings.Cut(host[1:], "]")
	if !closed {
		return false
	}
	ip := parseURIIPv6(address)
	if !ip.Is6() {
		return false
	}
	for _, r := range ip.Zone() {
		if !uriAlphanumeric(r) && r != '.' && r != '_' {
			return false
		}
	}
	if suffix == "" || suffix == ":" {
		return true
	}
	if suffix[0] != ':' {
		return false
	}
	_, err := strconv.ParseUint(suffix[1:], 10, 31)
	return err == nil
}

func parseURIIPv6(address string) netip.Addr {
	if ip, err := netip.ParseAddr(address); err == nil {
		return ip
	}
	// Java accepts leading zeros in an embedded IPv4 suffix. Normalize only
	// the validation copy so the original URI remains unchanged on the wire.
	address, zone, hasZone := strings.Cut(address, "%")
	colon := strings.LastIndexByte(address, ':')
	if colon < 0 {
		return netip.Addr{}
	}
	octets := strings.Split(address[colon+1:], ".")
	if len(octets) != 4 {
		return netip.Addr{}
	}
	for i, octet := range octets {
		n, err := strconv.ParseUint(octet, 10, 8)
		if err != nil {
			return netip.Addr{}
		}
		octets[i] = strconv.FormatUint(n, 10)
	}
	address = address[:colon+1] + strings.Join(octets, ".")
	if hasZone {
		address += "%" + zone
	}
	ip, _ := netip.ParseAddr(address)
	return ip
}

func validURIPart(value, reserved string) bool {
	for i, r := range value {
		switch {
		case uriAlphanumeric(r), strings.ContainsRune("-_.!~*'()", r), strings.ContainsRune(reserved, r):
		case r == '%' && i+2 < len(value) && uriHex(value[i+1]) && uriHex(value[i+2]):
		case r >= utf8.RuneSelf && !unicode.IsSpace(r) && !unicode.IsControl(r):
		default:
			return false
		}
	}
	return true
}

func uriAlphanumeric(r rune) bool {
	return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9'
}

func uriHex(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
}
