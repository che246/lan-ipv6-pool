package tunnel

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"strconv"
)

// Resolve 把 host:port 解析成 IPv6 地址：域名只查询 AAAA，IPv4 目标返回 ErrNoIPv6。
func Resolve(ctx context.Context, address string) (netip.AddrPort, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return netip.AddrPort{}, err
	}
	p, err := strconv.ParseUint(port, 10, 16)
	if err != nil {
		return netip.AddrPort{}, fmt.Errorf("tunnel: 端口无效 %q", port)
	}
	ip, err := netip.ParseAddr(host)
	if err != nil {
		ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip6", host)
		if err != nil {
			return netip.AddrPort{}, fmt.Errorf("%w: %s: %w", ErrNoIPv6, host, err)
		}
		if len(ips) == 0 {
			return netip.AddrPort{}, fmt.Errorf("%w: %s", ErrNoIPv6, host)
		}
		ip = ips[0]
	}
	if !ip.Is6() || ip.Is4In6() {
		return netip.AddrPort{}, fmt.Errorf("%w: %s", ErrNoIPv6, host)
	}
	return netip.AddrPortFrom(ip.WithZone(""), uint16(p)), nil
}
