// Package tunnel 在内核 IPv6 协议栈之上提供任意源地址的出站能力。
// 配合 local 路由（将前缀声明为本地地址）与 NDP 代答（ndppd），
// 每个连接可以通过 IPV6_TRANSPARENT 绑定池内任意 IPv6 地址作为源地址。
package tunnel

import (
	"context"
	"errors"
	"net"
	"net/netip"
)

var (
	ErrNotInPool = errors.New("tunnel: 源地址不在地址池内")
	ErrNoIPv6    = errors.New("tunnel: 目标没有 IPv6 地址")
)

// Dialer 是代理层所需的出站与地址池抽象。
type Dialer interface {
	Dial(ctx context.Context, src netip.Addr, network, address string) (net.Conn, error)
	ListenUDP(src netip.AddrPort) (net.PacketConn, error)
	RandomAddr() netip.Addr
	SpreadAddr(cidr int) netip.Addr
	StickyAddr(key string) netip.Addr
	Contains(a netip.Addr) bool
}
