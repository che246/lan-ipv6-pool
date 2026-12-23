# lan-ipv6-pool

在局域网运营商（光猫）已委派 IPv6 前缀的场景下，把前缀内任意 IPv6 地址作为出口，提供 SOCKS5 / HTTP 代理池。

- 不创建网卡、不改路由表、不封装隧道：完全复用内核 IPv6 协议栈
- 仅依赖 Go 标准库，无任何第三方 Go 依赖
- 同一端口同时提供 SOCKS5 和 HTTP 代理，支持用户名密码认证
- 通过用户名后缀控制出口：随机、固定会话、定时轮换、按子网轮换、指定 IP
- 自动发现 RA 下发的 /64 前缀并热更新，适配运营商动态前缀

## 原理

光猫把委派前缀路由到 LAN 口，局域网主机要能以该前缀内**任意地址**作为源地址收发，需要三件事同时成立：

1. `ip -6 route add local <prefix>/64 dev lo` —— 让内核把整个 /64 视为本地地址，接收发往池内任意地址的回包；
2. `ndppd` 对 `<prefix>/64` 代答 NA，并开启 `proxy_ndp=1` —— 让光猫在二层通过 NDP 把回包送到本机 MAC；
3. 出站 socket 设置 `IPV6_TRANSPARENT`（75）—— 允许绑定未配置在网卡上的任意池内源地址。

`scripts/sync-prefix.py` 自动维护第 1、2 项，第 3 项由 `tunnel/kernel.go` 在每个 socket 上设置。

## 构建

```bash
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o lan-ipv6-pool .
```

仅 Linux 支持（`kernel.go` 带 `//go:build linux` 标签）。Go 1.25.5+。

## 部署

前置依赖：`iproute2`、`ndppd`、`python3`，以及能返回 AAAA 记录的 DNS。

1. 安装二进制与脚本：

```bash
install -m 755 lan-ipv6-pool /usr/local/bin/lan-ipv6-pool
install -m 755 scripts/sync-prefix.py /usr/local/bin/lan-ipv6-pool-sync.py
install -m 644 scripts/sync-prefix.service scripts/lan-ipv6-pool.service /etc/systemd/system/
```

2. 修改配置（按需改接口名、监听地址、用户密码）：

```bash
mkdir -p /etc/lan-ipv6-pool
cp config.example.json /etc/lan-ipv6-pool/config.json
chmod 600 /etc/lan-ipv6-pool/config.json
```

3. 注意 `sync-prefix.service` 里的 `LAN_IFACE` 与 `sync-prefix.py` 的安装路径需与实际一致。

4. 启动：

```bash
systemctl daemon-reload
systemctl enable --now lan-ipv6-pool-sync lan-ipv6-pool
```

## 配置

```json
{
  "iface": "ens33",
  "listen": "127.0.0.1:1080",
  "users": {"alice": "change-me"}
}
```

| 字段 | 说明 |
|---|---|
| `iface` | 连接光猫 LAN 的网卡；也可用环境变量 `LAN_IFACE` 覆盖，默认 `ens33` |
| `listen` | SOCKS5/HTTP 共用监听地址；可用 `PROXY_LISTEN` 覆盖，默认 `:1080` |
| `users` | 用户名→密码；`PROXY_USER` / `PROXY_PASS` 可覆盖为单用户；为空时不要求认证 |

## 用户名后缀：选择出口 IP

| 用户名示例 | 出口 |
|---|---|
| `alice` | 每条连接随机 |
| `alice-cidr-64` | 每条连接随机，按 /64 子网轮换 |
| `alice-session-abc` | 固定 IP（无状态哈希，重启不变，前缀不变时） |
| `alice-session-abc-ttl-10` | 固定 IP，10 分钟后换新 |
| `alice-session-abc-cidr-64` | 固定 IP，不同会话落在不同 /64 |
| `alice-ttl-10` | 该用户所有连接共用一个 IP，每 10 分钟换新 |
| `alice-ip-240e-3b2-7673-2c30--abcd` | 指定地址（`:` 写成 `-`，空 `::` 写成 `--`） |

后缀顺序任意，除 `-ip-` 外可组合；先验密码再报后缀错误。

## 使用

```bash
curl -x socks5h://alice-session-job1:change-me@127.0.0.1:1080 https://api64.ipify.org
curl -x http://alice:change-me@127.0.0.1:1080 https://example.com
```

推荐 `socks5h://`，由代理解析域名（只查 AAAA）。

## 限制

- 只出 IPv6：目标没有 AAAA 记录时直接拒绝，不回退 IPv4
- 需要 DNS 能正确返回 AAAA；若内网 DNS 屏蔽 AAAA，需更换 DNS
- 出口可达性取决于运营商对目标端口/地址的策略
- 动态前缀变化时，固定会话的 IP 会随新前缀重算
- 仅 Linux
