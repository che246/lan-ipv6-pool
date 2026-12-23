//go:build linux

// lan-ipv6-pool：复用内核 IPv6 协议栈，在局域网运营商委派的前缀内提供
// SOCKS5/HTTP 代理池，每条连接可用池内任意 IPv6 地址作为出口。
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"os/signal"
	"regexp"
	"strings"
	"syscall"
	"time"

	"lan-ipv6-pool/proxy"
	"lan-ipv6-pool/tunnel"
)

type config struct {
	Iface  string            `json:"iface"`  // 内网接口，默认 ens33
	Listen string            `json:"listen"` // SOCKS5/HTTP 共用监听地址
	Users  map[string]string `json:"users"`
}

var raPrefixRe = regexp.MustCompile(`^\s*([0-9a-fA-F:]+::)/(\d+)\s`)

// raPrefixes 从内核路由表读取接口上由 RA 下发的公网 /64 前缀。
func raPrefixes(iface string) ([]netip.Prefix, error) {
	out, err := exec.Command("ip", "-6", "route", "show", "dev", iface, "proto", "ra").Output()
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var res []netip.Prefix
	for _, line := range strings.Split(string(out), "\n") {
		m := raPrefixRe.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		addr, err := netip.ParseAddr(m[1])
		if err != nil || !addr.Is6() || addr.IsLinkLocalUnicast() || addr.IsPrivate() {
			continue
		}
		pfx := netip.PrefixFrom(addr, 64).Masked()
		if !seen[pfx.String()] {
			seen[pfx.String()] = true
			res = append(res, pfx)
		}
	}
	return res, nil
}

func samePrefixes(a, b []netip.Prefix) bool {
	if len(a) != len(b) {
		return false
	}
	m := make(map[string]bool, len(a))
	for _, p := range a {
		m[p.String()] = true
	}
	for _, p := range b {
		if !m[p.String()] {
			return false
		}
	}
	return true
}

func prefixStrings(ps []netip.Prefix) []string {
	s := make([]string, len(ps))
	for i, p := range ps {
		s[i] = p.String()
	}
	return s
}

func main() {
	path := flag.String("c", "/etc/lan-ipv6-pool/config.json", "配置文件路径")
	flag.Parse()
	var cfg config
	if b, err := os.ReadFile(*path); err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			fatal("读取配置", err)
		}
	} else if err := json.Unmarshal(b, &cfg); err != nil {
		fatal("解析配置", err)
	}
	if v := os.Getenv("LAN_IFACE"); v != "" {
		cfg.Iface = v
	}
	if cfg.Iface == "" {
		cfg.Iface = "ens33"
	}
	if v := os.Getenv("PROXY_LISTEN"); v != "" {
		cfg.Listen = v
	}
	if u, p := os.Getenv("PROXY_USER"), os.Getenv("PROXY_PASS"); u != "" || p != "" {
		cfg.Users = map[string]string{u: p}
	}
	if cfg.Listen == "" {
		cfg.Listen = ":1080"
	}
	for u, p := range cfg.Users {
		if u == "" || p == "" {
			fatal("配置", errors.New("代理用户名和密码不能为空"))
		}
	}
	pfx, err := raPrefixes(cfg.Iface)
	if err != nil || len(pfx) == 0 {
		fatal("发现 RA 前缀", fmt.Errorf("iface=%s err=%v prefixes=%v", cfg.Iface, err, pfx))
	}
	t, err := tunnel.NewKernel(pfx)
	if err != nil {
		fatal("创建内核隧道", err)
	}
	// 仅监听 IPv4：局域网客户端经 IPv4 接入，出站仍走 IPv6 地址池。
	// 用 tcp4 而非 tcp，避免 Go 在 bindv6only=0 时把通配符地址提升为 IPv6 双栈监听。
	l, err := net.Listen("tcp4", cfg.Listen)
	if err != nil {
		fatal("监听", err)
	}
	defer l.Close()
	p := &proxy.Proxy{Tunnel: t, Users: cfg.Users}
	auth := "关闭"
	if n := len(cfg.Users); n > 0 {
		auth = fmt.Sprintf("%d 个用户", n)
	}
	slog.Info("已启动", "iface", cfg.Iface, "prefixes", prefixStrings(pfx),
		"listen", l.Addr(), "protocols", "socks5+http", "auth", auth)

	// 动态前缀刷新：每 15 秒检查 RA 前缀，变化时热更新地址池。
	go func() {
		for range time.Tick(15 * time.Second) {
			cur, err := raPrefixes(cfg.Iface)
			if err != nil || len(cur) == 0 {
				continue
			}
			if !samePrefixes(pfx, cur) {
				if err := t.SetPrefixes(cur); err == nil {
					pfx = cur
					slog.Info("前缀已变化，更新地址池", "prefixes", prefixStrings(cur))
				}
			}
		}
	}()

	errc := make(chan error, 1)
	go func() { errc <- p.Serve(l) }()
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	select {
	case s := <-sig:
		slog.Info("收到信号，退出", "signal", s)
	case err := <-errc:
		if err != nil && !errors.Is(err, net.ErrClosed) {
			fatal("服务", err)
		}
	}
}

func fatal(msg string, err error) {
	fmt.Fprintln(os.Stderr, "错误:", msg, err)
	os.Exit(1)
}
