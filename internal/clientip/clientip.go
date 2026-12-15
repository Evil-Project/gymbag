// Package clientip resolves the client address of a request that may have passed through trusted proxies.
package clientip

import (
	"net/netip"
	"strings"
)

// Resolve returns the client IP of a request whose TCP peer is peerIP. X-Forwarded-For (xff, every header line
// in order) and X-Real-IP (xRealIP) are only consulted when peerIP is inside trusted.
//
// The hops of all X-Forwarded-For lines are walked right to left, skipping trusted proxies, and the first other
// hop is the client. Proxies such as HAProxy (option forwardfor) add their own header line after the client's
// instead of appending to it, so reading only the first line would trust whatever the client sent. A hop that is
// not an IP address can only have come from the client, so the trusted peer is returned instead.
func Resolve(peerIP string, xff []string, xRealIP string, trusted []netip.Prefix) string {
	if len(trusted) == 0 {
		return peerIP
	}
	if peer, ok := ParseAddr(peerIP); !ok || !inPrefixes(peer, trusted) {
		return peerIP
	}
	for i := len(xff) - 1; i >= 0; i-- {
		line := xff[i]
		for line != "" {
			hop := line
			if comma := strings.LastIndexByte(line, ','); comma >= 0 {
				hop, line = line[comma+1:], line[:comma]
			} else {
				line = ""
			}
			hop = strings.TrimSpace(hop)
			if hop == "" {
				continue
			}
			addr, ok := ParseAddr(hop)
			if !ok {
				return peerIP
			}
			if !inPrefixes(addr, trusted) {
				return addr.String()
			}
		}
	}
	if addr, ok := ParseAddr(strings.TrimSpace(xRealIP)); ok {
		return addr.String()
	}
	return peerIP
}

// IsTrusted reports whether peerIP (the TCP peer of a request) is inside one of the trusted proxy prefixes.
func IsTrusted(peerIP string, trusted []netip.Prefix) bool {
	if len(trusted) == 0 {
		return false
	}
	peer, ok := ParseAddr(peerIP)
	return ok && inPrefixes(peer, trusted)
}

// ParseAddr parses an IP address as written in forwarding headers ("203.0.113.7", "2001:db8::1",
// "[2001:db8::1]", or with a port such as "203.0.113.7:4711") into its normalized form: IPv4-mapped IPv6
// addresses become IPv4 and zones are dropped, so one client cannot appear under several spellings.
func ParseAddr(s string) (netip.Addr, bool) {
	if s == "" {
		return netip.Addr{}, false
	}
	addr, err := netip.ParseAddr(s)
	if err != nil {
		if ap, apErr := netip.ParseAddrPort(s); apErr == nil {
			addr = ap.Addr()
		} else if len(s) > 2 && s[0] == '[' && s[len(s)-1] == ']' {
			if addr, err = netip.ParseAddr(s[1 : len(s)-1]); err != nil {
				return netip.Addr{}, false
			}
		} else {
			return netip.Addr{}, false
		}
	}
	return addr.Unmap().WithZone(""), true
}

// RateLimitKey returns the key per-client rate limits count under: the address itself for IPv4, and its /64 prefix
// for IPv6. A single customer usually controls a whole /64, so keying on the full IPv6 address would let it rotate
// through 2^64 source addresses and start a fresh rate-limit window with every request.
func RateLimitKey(ip string) string {
	if strings.IndexByte(ip, ':') < 0 {
		return ip
	}
	addr, err := netip.ParseAddr(ip)
	if err != nil {
		return ip
	}
	if addr.Is4In6() {
		return addr.Unmap().String()
	}
	return netip.PrefixFrom(addr.WithZone(""), 64).Masked().String()
}

// inPrefixes reports whether addr is inside one of prefixes. addr is normalized (IPv4-mapped IPv6 unmapped), so an
// IPv4-mapped prefix such as ::ffff:10.0.0.0/104 is also compared in its IPv4 form.
func inPrefixes(addr netip.Addr, prefixes []netip.Prefix) bool {
	for _, p := range prefixes {
		if p.Contains(addr) {
			return true
		}
		if addr.Is4() && p.Addr().Is4In6() && p.Bits() >= 96 {
			if netip.PrefixFrom(p.Addr().Unmap(), p.Bits()-96).Contains(addr) {
				return true
			}
		}
	}
	return false
}
