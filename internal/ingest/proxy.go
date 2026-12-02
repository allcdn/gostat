package ingest

import (
	"net"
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
	candidates := []struct {
		raw    string
		source string
	}{
		{firstForwardedFor(r.Header.Values("Forwarded")), "forwarded"},
		{firstXFF(r.Header.Values("X-Forwarded-For")), "xff"},
		{strings.TrimSpace(r.Header.Get("X-Real-IP")), "x_real_ip"},
	}
	for _, candidate := range candidates {
		addr, ok := parseIP(candidate.raw)
		if ok {
			return ClientIP{Addr: addr, Source: candidate.source, Version: version(addr)}
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	addr, _ := parseIP(host)
	return ClientIP{Addr: addr, Source: "tcp", Version: version(addr)}
}

func firstForwardedFor(values []string) string {
	for _, value := range values {
		for _, element := range strings.Split(value, ",") {
			for _, parameter := range strings.Split(element, ";") {
				key, val, ok := strings.Cut(strings.TrimSpace(parameter), "=")
				if !ok || !strings.EqualFold(strings.TrimSpace(key), "for") {
					continue
				}
				raw := strings.Trim(strings.TrimSpace(val), `"`)
				if raw == "" || strings.EqualFold(raw, "unknown") || strings.HasPrefix(raw, "_") {
					continue
				}
				if strings.HasPrefix(raw, "[") {
					if end := strings.Index(raw, "]"); end > 0 {
						raw = raw[1:end]
					}
				} else if host, _, err := net.SplitHostPort(raw); err == nil {
					raw = host
				}
				if addr, ok := parseIP(raw); ok {
					return addr.String()
				}
			}
		}
	}
	return ""
}

func firstXFF(values []string) string {
	for _, value := range values {
		for _, item := range strings.Split(value, ",") {
			raw := strings.TrimSpace(item)
			if addr, ok := parseIP(raw); ok {
				return addr.String()
			}
		}
	}
	return ""
}

func parseIP(raw string) (netip.Addr, bool) {
	raw = strings.TrimSpace(strings.Trim(raw, `"`))
	if raw == "" || strings.EqualFold(raw, "unknown") || strings.HasPrefix(raw, "_") {
		return netip.Addr{}, false
	}
	if host, _, err := net.SplitHostPort(raw); err == nil {
		raw = host
	}
	addr, err := netip.ParseAddr(raw)
	if err != nil {
		return netip.Addr{}, false
	}
	if addr.Is4In6() {
		addr = addr.Unmap()
	}
	if addr.IsUnspecified() || addr.IsLinkLocalUnicast() {
		return netip.Addr{}, false
	}
	return addr, true
}

func version(addr netip.Addr) int {
	if !addr.IsValid() {
		return 0
	}
	if addr.Is4() {
		return 4
	}
	return 6
}
