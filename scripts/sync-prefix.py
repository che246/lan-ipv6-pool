#!/usr/bin/env python3
"""同步 RA 下发的公网 /64 前缀到 local 路由表，并托管 ndppd 对该前缀代答 NA。

需以 root 运行（或由 systemd 服务托管）。依赖：iproute2、ndppd、sysctl。
仅在前缀变化时重启 ndppd，避免抖动。
"""
import os
import re
import subprocess
import time
import signal

IFACE = os.environ.get("LAN_IFACE", "ens33")
NDPPD_CONF = os.environ.get("NDPPD_CONF", "/etc/ndppd.conf")
running = True
ndppd_proc = None
current_prefixes = None


def sh(cmd):
    return subprocess.run(cmd, shell=True, capture_output=True, text=True).stdout


def ra_prefixes():
    out = sh("ip -6 route show dev %s proto ra" % IFACE)
    pfx = set()
    for line in out.splitlines():
        m = re.match(r"\s*([0-9a-fA-F:]+::)/\d+\s", line)
        if m and not m.group(1).startswith("fe80"):
            pfx.add(m.group(1).lower() + "/64")
    return pfx


def local_routes():
    out = sh("ip -6 route show table local")
    pfx = set()
    for line in out.splitlines():
        m = re.match(r"local\s+([0-9a-fA-F:]+::)/\d+\s+dev\s+lo", line)
        if m:
            pfx.add(m.group(1).lower() + "/64")
    return pfx


def stop_ndppd():
    global ndppd_proc
    if ndppd_proc is not None and ndppd_proc.poll() is None:
        ndppd_proc.terminate()
        try:
            ndppd_proc.wait(timeout=3)
        except subprocess.TimeoutExpired:
            ndppd_proc.kill()
    ndppd_proc = None


def start_ndppd(prefixes):
    global ndppd_proc
    conf = "proxy %s {\n" % IFACE
    for p in sorted(prefixes):
        conf += "    rule %s {\n        static\n    }\n" % p
    conf += "}\n"
    open(NDPPD_CONF, "w").write(conf)
    stop_ndppd()
    ndppd_proc = subprocess.Popen(["/usr/sbin/ndppd", "-c", NDPPD_CONF])
    print("ndppd started for", sorted(prefixes), "pid", ndppd_proc.pid, flush=True)


def sync():
    global current_prefixes
    want = ra_prefixes()
    have = local_routes()
    for p in want - have:
        subprocess.run("ip -6 route add local %s dev lo" % p, shell=True, capture_output=True)
        print("add local", p, flush=True)
    for p in have - want:
        subprocess.run("ip -6 route del local %s dev lo" % p, shell=True, capture_output=True)
        print("del local", p, flush=True)
    subprocess.run("sysctl -w net.ipv6.conf.all.proxy_ndp=1 >/dev/null", shell=True, capture_output=True)
    subprocess.run("sysctl -w net.ipv6.conf.%s.proxy_ndp=1 >/dev/null" % IFACE, shell=True, capture_output=True)
    if (want != current_prefixes or ndppd_proc is None or ndppd_proc.poll() is not None) and want:
        start_ndppd(want)
        current_prefixes = set(want)


def stop(s, f):
    global running
    running = False


signal.signal(signal.SIGTERM, stop)
signal.signal(signal.SIGINT, stop)

try:
    while running:
        try:
            sync()
        except Exception as e:
            print("sync err:", e, flush=True)
        time.sleep(15)
finally:
    stop_ndppd()
