package ingest

import "net/netip"

// IsGlobalUnicast 也会匹配特殊用途地址段。对请求头候选地址应用 IANA IPv4 和 IPv6
// 特殊用途地址注册表，并按网段从具体到宽泛的顺序匹配。
type headerIPRange struct {
	prefix netip.Prefix
	public bool
}

var headerIPv4Ranges = [...]headerIPRange{
	{netip.MustParsePrefix("192.0.0.9/32"), true},
	{netip.MustParsePrefix("192.0.0.10/32"), true},
	{netip.MustParsePrefix("0.0.0.0/8"), false},
	{netip.MustParsePrefix("100.64.0.0/10"), false},
	{netip.MustParsePrefix("192.0.0.0/24"), false},
	{netip.MustParsePrefix("192.0.2.0/24"), false},
	{netip.MustParsePrefix("192.88.99.0/24"), false},
	{netip.MustParsePrefix("198.18.0.0/15"), false},
	{netip.MustParsePrefix("198.51.100.0/24"), false},
	{netip.MustParsePrefix("203.0.113.0/24"), false},
	{netip.MustParsePrefix("240.0.0.0/4"), false},
}

var headerIPv6Ranges = [...]headerIPRange{
	{netip.MustParsePrefix("64:ff9b::/96"), true},
	{netip.MustParsePrefix("2001:1::1/128"), true},
	{netip.MustParsePrefix("2001:1::2/128"), true},
	{netip.MustParsePrefix("2001:1::3/128"), true},
	{netip.MustParsePrefix("2001:3::/32"), true},
	{netip.MustParsePrefix("2001:4:112::/48"), true},
	{netip.MustParsePrefix("2001:20::/28"), true},
	{netip.MustParsePrefix("2001:30::/28"), true},
	{netip.MustParsePrefix("2001::/23"), false},
	{netip.MustParsePrefix("2001:db8::/32"), false},
	{netip.MustParsePrefix("2002::/16"), false},
	{netip.MustParsePrefix("3ffe::/16"), false},
	{netip.MustParsePrefix("3fff::/20"), false},
	{netip.MustParsePrefix("2000::/3"), true},
}

func publicHeaderIP(raw string) netip.Addr {
	addr := parseNodeIP(raw)
	if addr.Zone() != "" {
		return netip.Addr{}
	}
	addr = addr.Unmap()
	if !addr.IsGlobalUnicast() || addr.IsPrivate() {
		return netip.Addr{}
	}
	ranges := headerIPv4Ranges[:]
	if addr.Is6() {
		ranges = headerIPv6Ranges[:]
	}
	for _, block := range ranges {
		if block.prefix.Contains(addr) {
			if block.public {
				return addr
			}
			return netip.Addr{}
		}
	}
	if addr.Is4() {
		return addr
	}
	return netip.Addr{}
}
