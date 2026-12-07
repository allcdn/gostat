package ingest

import (
	"net/http"
	"net/netip"
	"strings"
)

type ClientIP struct {
	Addr    netip.Addr
	Source  string
	Version int
}

// ResolveTrustedClientIP 仅在直接对端属于受信代理时读取转发链。
// 多个头同时存在时按 Forwarded、X-Forwarded-For、X-Real-IP 的顺序解析。
func ResolveTrustedClientIP(r *http.Request, trusted []netip.Prefix) ClientIP {
	peer := peerClientIP(r)
	if !trustedAddress(peer.Addr, trusted) {
		return peer
	}
	if nodes, present := forwardedNodes(r); present {
		return clientFromChain(nodes, "forwarded", trusted, peer)
	}
	if nodes, present := xffNodes(r); present {
		return clientFromChain(nodes, "xff", trusted, peer)
	}
	if addr, present := realIPNode(r); present {
		if addr.IsValid() {
			return clientIP(addr, "x_real_ip")
		}
		return peer
	}
	return peer
}

func ResolveClientIP(r *http.Request) ClientIP {
	for _, line := range r.Header.Values("Forwarded") {
		for line != "" {
			field, rest := cutForwardedParam(line)
			line = rest
			key, value, ok := strings.Cut(field, "=")
			if ok && strings.EqualFold(strings.TrimSpace(key), "for") {
				if addr := publicHeaderIP(value); addr.IsValid() {
					return clientIP(addr, "forwarded")
				}
			}
		}
	}
	for _, line := range r.Header.Values("X-Forwarded-For") {
		for value := range strings.SplitSeq(line, ",") {
			if addr := publicHeaderIP(value); addr.IsValid() {
				return clientIP(addr, "xff")
			}
		}
	}
	if values := r.Header.Values("X-Real-IP"); len(values) == 1 {
		if addr := publicHeaderIP(values[0]); addr.IsValid() {
			return clientIP(addr, "x_real_ip")
		}
	}
	return peerClientIP(r)
}

func peerClientIP(r *http.Request) ClientIP {
	// 私网 TCP 对端仍是有效的 IP 事实。接口区域标识仅在本机有效。
	endpoint, err := netip.ParseAddrPort(r.RemoteAddr)
	peer := endpoint.Addr()
	if err != nil {
		peer, _ = netip.ParseAddr(r.RemoteAddr)
	}
	peer = peer.WithZone("").Unmap()
	if peer.IsUnspecified() {
		peer = netip.Addr{}
	}
	return clientIP(peer, "tcp")
}

func trustedAddress(addr netip.Addr, trusted []netip.Prefix) bool {
	for _, prefix := range trusted {
		if prefix.Contains(addr) {
			return true
		}
	}
	return false
}

func clientFromChain(nodes []netip.Addr, source string, trusted []netip.Prefix, fallback ClientIP) ClientIP {
	for i := len(nodes) - 1; i >= 0; i-- {
		addr := nodes[i]
		if trustedAddress(addr, trusted) {
			continue
		}
		return clientIP(addr, source)
	}
	if len(nodes) > 0 {
		return clientIP(nodes[0], source)
	}
	return fallback
}

func forwardedNodes(r *http.Request) ([]netip.Addr, bool) {
	lines := r.Header.Values("Forwarded")
	if len(lines) == 0 {
		return nil, false
	}
	var nodes []netip.Addr
	for _, line := range lines {
		for line != "" {
			field, rest := cutForwardedParam(line)
			line = rest
			key, value, ok := strings.Cut(field, "=")
			if !ok || !strings.EqualFold(strings.TrimSpace(key), "for") {
				continue
			}
			addr := parseNodeIP(value)
			if !validChainAddress(addr) {
				return nil, true
			}
			nodes = append(nodes, addr)
		}
	}
	return nodes, len(nodes) > 0
}

func xffNodes(r *http.Request) ([]netip.Addr, bool) {
	lines := r.Header.Values("X-Forwarded-For")
	if len(lines) == 0 {
		return nil, false
	}
	var nodes []netip.Addr
	for _, line := range lines {
		for value := range strings.SplitSeq(line, ",") {
			addr := parseNodeIP(value)
			if !validChainAddress(addr) {
				return nil, true
			}
			nodes = append(nodes, addr)
		}
	}
	return nodes, true
}

func realIPNode(r *http.Request) (netip.Addr, bool) {
	values := r.Header.Values("X-Real-IP")
	if len(values) == 0 {
		return netip.Addr{}, false
	}
	if len(values) != 1 {
		return netip.Addr{}, true
	}
	addr := parseNodeIP(values[0])
	if !validChainAddress(addr) {
		return netip.Addr{}, true
	}
	return addr, true
}

func validChainAddress(addr netip.Addr) bool {
	return addr.IsValid() && addr.Zone() == "" && !addr.IsUnspecified() && !addr.IsMulticast()
}

// 带引号的 Forwarded 参数本身可能包含逗号、分号和转义引号。
func cutForwardedParam(line string) (field, rest string) {
	quoted := false
	for i := 0; i < len(line); i++ {
		switch line[i] {
		case '"':
			quoted = !quoted
		case '\\':
			if quoted {
				i++
			}
		case ',', ';':
			if !quoted {
				return line[:i], line[i+1:]
			}
		}
	}
	return line, ""
}

func parseNodeIP(raw string) netip.Addr {
	raw = strings.TrimSpace(raw)
	if len(raw) >= 2 && raw[0] == '"' && raw[len(raw)-1] == '"' {
		raw = raw[1 : len(raw)-1]
	}
	if len(raw) >= 2 && raw[0] == '[' && raw[len(raw)-1] == ']' {
		addr, _ := netip.ParseAddr(raw[1 : len(raw)-1])
		if addr.Is6() {
			return addr
		}
		return netip.Addr{}
	}
	if addr, err := netip.ParseAddr(raw); err == nil {
		return addr
	}
	endpoint, _ := netip.ParseAddrPort(raw)
	return endpoint.Addr()
}

func clientIP(addr netip.Addr, source string) ClientIP {
	addr = addr.WithZone("").Unmap()
	version := 0
	if addr.Is4() {
		version = 4
	} else if addr.Is6() {
		version = 6
	}
	return ClientIP{Addr: addr, Source: source, Version: version}
}
