"""Keep INPUT exceptions limited to Docker bridges and published bindings."""

import ipaddress
import json
import re
import shlex
import subprocess
import sys
import time

CHAIN = "homelab-docker-pub"


def run(args, **kwargs):
    return subprocess.run(args, check=True, text=True, capture_output=True,
                          timeout=20, **kwargs).stdout


def published_rules(containers, networks):
    bridges = set()
    for network in networks:
        if network.get("Driver") != "bridge":
            continue
        options = network.get("Options") or {}
        bridge = options.get("com.docker.network.bridge.name")
        if not bridge:
            bridge = "docker0" if network["Name"] == "bridge" else "br-" + network["Id"][:12]
        if re.fullmatch(r"[A-Za-z0-9_.:-]{1,15}", bridge):
            bridges.add(bridge)

    bindings = set()
    for container in containers:
        for key, entries in (container.get("NetworkSettings", {}).get("Ports") or {}).items():
            _, _, protocol = key.partition("/")
            if protocol not in ("tcp", "udp"):
                continue
            for entry in entries or []:
                address = ipaddress.ip_address(entry["HostIp"])
                port = int(entry["HostPort"])
                if address.is_loopback or not 1 <= port <= 65535:
                    continue
                bindings.add((address.version, protocol, port,
                              "" if address.is_unspecified else str(address)))

    result = {4: [], 6: []}
    for family, protocol, port, address in sorted(bindings):
        for bridge in sorted(bridges):
            rule = ["-i", bridge, "-p", protocol, "-m", protocol, "--dport", str(port)]
            if address:
                rule += ["-d", address]
            rule += ["-m", "addrtype", "--dst-type", "LOCAL", "-j", "nixos-fw-accept"]
            result[family].append(rule)
    return result


def snapshot():
    ids = run(["docker", "ps", "-q", "--no-trunc"]).split()
    containers = json.loads(run(["docker", "inspect", *ids])) if ids else []
    ids = run(["docker", "network", "ls", "--filter", "driver=bridge", "-q"]).split()
    networks = json.loads(run(["docker", "network", "inspect", *ids])) if ids else []
    return published_rules(containers, networks)


def apply(family, rules):
    cmd = "iptables" if family == 4 else "ip6tables"
    # Firewall reloads can remove the chain or empty it without changing Docker.
    run([cmd, "-w", "-S", "nixos-fw"])
    subprocess.run([cmd, "-w", "-N", CHAIN], capture_output=True, timeout=20)
    desired = ["-A " + CHAIN + " " + shlex.join(rule) for rule in rules]
    current = run([cmd, "-w", "-S", CHAIN]).splitlines()[1:]
    # iptables can canonicalize /32 and /128 destinations; compare parsed rules
    # after stripping these host-only prefixes.
    normalize = lambda lines: [[v.removesuffix("/32").removesuffix("/128")
                                for v in shlex.split(line)] for line in lines]
    if normalize(current) != normalize(desired):
        payload = "*filter\n-F " + CHAIN + "\n" + "\n".join(desired) + "\nCOMMIT\n"
        run([cmd + "-restore", "-w", "--noflush"], input=payload)
        print(f"IPv{family}: updated {len(rules)} Docker published-port rules", flush=True)
    check = subprocess.run([cmd, "-w", "-C", "nixos-fw", "-j", CHAIN],
                           capture_output=True, timeout=20)
    if check.returncode:
        run([cmd, "-w", "-I", "nixos-fw", "1", "-j", CHAIN])


def main():
    if sys.argv[1:] == ["--flush"]:
        for cmd in ("iptables", "ip6tables"):
            subprocess.run([cmd, "-w", "-F", CHAIN], capture_output=True, timeout=20)
        return
    while True:
        try:
            for family, rules in snapshot().items():
                apply(family, rules)
        except (OSError, ValueError, KeyError, subprocess.SubprocessError) as exc:
            print(f"Docker published-port firewall: {exc}; retrying", file=sys.stderr, flush=True)
        time.sleep(5)


if __name__ == "__main__":
    main()
