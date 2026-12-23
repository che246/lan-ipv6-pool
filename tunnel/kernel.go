//go:build linux

package tunnel

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"net"
	"net/netip"
	"sync"
	"sync/atomic"
	"syscall"
)

// IPV6_TRANSPARENT（/usr/include/linux/in6.h）：允许绑定并发送任意源地址，
// 并使内核在 local 路由表命中该地址时接收回包。
const ipv6Transparent = 75

// KernelTunnel 复用内核 IPv6 协议栈做出口，通过池内任意源地址收发。
// 前置条件（由外部脚本配置，见 scripts/sync-prefix.py）：
//  1. 把可用 /64 前缀加入 local 路由表：ip -6 route add local <prefix> dev lo
//  2. 开启 proxy_ndp 并运行 ndppd 对 <prefix> 代答 NA，让上行走 NDP 把回包送到本机
//  3. 每个 socket 设置 IPV6_TRANSPARENT，从而 bind 任意池内源地址
//
// 前缀集合可通过 SetPrefixes 热更新，以适应运营商动态前缀。
type KernelTunnel struct {
	mu        sync.RWMutex
	pool      pool
	spreadSeq atomic.Uint64
}

var _ Dialer = (*KernelTunnel)(nil)

// NewKernel 创建内核态隧道，prefixes 为可用作源地址的 IPv6 前缀。
func NewKernel(prefixes []netip.Prefix) (*KernelTunnel, error) {
	t := &KernelTunnel{}
	if err := t.SetPrefixes(prefixes); err != nil {
		return nil, err
	}
	t.spreadSeq.Store(rand.Uint64())
	return t, nil
}

// SetPrefixes 热替换地址池；前缀变化时由调用方同步更新 local 路由与 ndppd。
func (t *KernelTunnel) SetPrefixes(prefixes []netip.Prefix) error {
	if len(prefixes) == 0 {
		return errors.New("tunnel: 至少需要一个 IPv6 前缀")
	}
	p := make(pool, len(prefixes))
	for i, pfx := range prefixes {
		if !pfx.IsValid() || !pfx.Addr().Is6() || pfx.Addr().Is4In6() {
			return fmt.Errorf("tunnel: %s 不是 IPv6 前缀", pfx)
		}
		p[i] = pfx.Masked()
	}
	t.mu.Lock()
	t.pool = p
	t.mu.Unlock()
	return nil
}

func (t *KernelTunnel) getPool() pool {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.pool
}

func (t *KernelTunnel) RandomAddr() netip.Addr { return t.getPool().random() }
func (t *KernelTunnel) SpreadAddr(cidr int) netip.Addr {
	return t.getPool().spread(cidr, t.spreadSeq.Add(1))
}
func (t *KernelTunnel) StickyAddr(key string) netip.Addr { return t.getPool().sticky(key) }
func (t *KernelTunnel) Contains(a netip.Addr) bool       { return t.getPool().contains(a) }

// transparentControl 作为 net.Dialer.Control / net.ListenConfig.Control，
// 在 socket 创建后、bind 之前设置 IPV6_TRANSPARENT。
func transparentControl(network, address string, c syscall.RawConn) error {
	var sockErr error
	if err := c.Control(func(fd uintptr) {
		sockErr = syscall.SetsockoptInt(int(fd), syscall.IPPROTO_IPV6, ipv6Transparent, 1)
	}); err != nil {
		return err
	}
	return sockErr
}

// Dial 以 src（零值则随机）为源地址连接 address（host:port），network 为 tcp/tcp6/udp/udp6。
func (t *KernelTunnel) Dial(ctx context.Context, src netip.Addr, network, address string) (net.Conn, error) {
	if !src.IsValid() {
		src = t.RandomAddr()
	} else if !t.Contains(src) {
		return nil, ErrNotInPool
	}
	dst, err := Resolve(ctx, address)
	if err != nil {
		return nil, err
	}
	var local net.Addr
	switch network {
	case "tcp", "tcp6":
		local = &net.TCPAddr{IP: src.AsSlice(), Port: 0}
		network = "tcp6"
	case "udp", "udp6":
		local = &net.UDPAddr{IP: src.AsSlice(), Port: 0}
		network = "udp6"
	default:
		return nil, fmt.Errorf("tunnel: 不支持的 network %q", network)
	}
	d := net.Dialer{LocalAddr: local, Control: transparentControl}
	return d.DialContext(ctx, network, dst.String())
}

// ListenUDP 在池内地址 src 上打开非 connected 的 UDP socket，供 SOCKS5 UDP ASSOCIATE 使用。
func (t *KernelTunnel) ListenUDP(src netip.AddrPort) (net.PacketConn, error) {
	if !t.Contains(src.Addr()) {
		return nil, ErrNotInPool
	}
	lc := net.ListenConfig{Control: transparentControl}
	return lc.ListenPacket(context.Background(), "udp6", src.String())
}
