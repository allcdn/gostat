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
	version := 0
	if addr.Is4() {
		version = 4
	} else if addr.Is6() {
		version = 6
	}
	return ClientIP{Addr: addr, Source: source, Version: version}
}
