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
    bridges_by_name = {}
    bridges_by_id = {}
    all_bridges = set()
    for network in networks:
        if network.get("Driver") != "bridge":
            continue
        options = network.get("Options") or {}
        bridge = options.get("com.docker.network.bridge.name")
        net_name = network.get("Name") or ""
        net_id = network.get("Id") or ""
        if not bridge:
            bridge = "docker0" if net_name == "bridge" else "br-" + net_id[:12]
        if re.fullmatch(r"[A-Za-z0-9_.:-]{1,15}", bridge):
            all_bridges.add(bridge)
            if net_name:
                bridges_by_name[net_name] = bridge
            if net_id:
                bridges_by_id[net_id] = bridge

    scoped_rules = set()
    for container in containers:
        net_settings = container.get("NetworkSettings") or {}
        attached = net_settings.get("Networks")
        if attached is None:
            target_bridges = all_bridges
        else:
            target_bridges = set()
            for net_name, net_info in attached.items():
                if net_name in bridges_by_name:
                    target_bridges.add(bridges_by_name[net_name])
                net_id = (net_info or {}).get("NetworkID") or ""
                if net_id in bridges_by_id:
                    target_bridges.add(bridges_by_id[net_id])
        if not target_bridges:
            continue

        for key, entries in (net_settings.get("Ports") or {}).items():
            _, _, protocol = key.partition("/")
            if protocol not in ("tcp", "udp"):
                continue
            for entry in entries or []:
                try:
                    raw_ip = entry.get("HostIp")
                    if raw_ip is None or raw_ip == "":
                        raw_ip = "0.0.0.0"
                    address = ipaddress.ip_address(raw_ip)
                    port = int(entry["HostPort"])
                except (AttributeError, KeyError, TypeError, ValueError) as exc:
                    print(f"Docker published-port firewall: skipping malformed binding {entry!r}: {exc}",
                          file=sys.stderr, flush=True)
                    continue
                if address.is_loopback or not 1 <= port <= 65535:
                    continue
                dest = "" if address.is_unspecified else str(address)
                for bridge in target_bridges:
                    scoped_rules.add((address.version, protocol, port, dest, bridge))

    result = {4: [], 6: []}
    for family, protocol, port, address, bridge in sorted(scoped_rules):
        rule = []
        if address:
            rule += ["-d", address]
        rule += ["-i", bridge, "-p", protocol, "-m", protocol, "--dport", str(port),
                 "-m", "addrtype", "--dst-type", "LOCAL", "-j", "nixos-fw-accept"]
        result[family].append(rule)
    return result


def snapshot():
    ids = run(["docker", "ps", "-q", "--no-trunc"]).split()
    containers = []
    if ids:
        try:
            containers = json.loads(run(["docker", "inspect", *ids]))
        except subprocess.CalledProcessError:
            # Tolerate short-lived containers that exited between `docker ps` and `docker inspect`.
            for cid in ids:
                try:
                    containers.extend(json.loads(run(["docker", "inspect", cid])))
                except (subprocess.CalledProcessError, ValueError):
                    continue
    net_ids = run(["docker", "network", "ls", "--filter", "driver=bridge", "-q"]).split()
    networks = []
    if net_ids:
        try:
            networks = json.loads(run(["docker", "network", "inspect", *net_ids]))
        except subprocess.CalledProcessError:
            for nid in net_ids:
                try:
                    networks.extend(json.loads(run(["docker", "network", "inspect", nid])))
                except (subprocess.CalledProcessError, ValueError):
                    continue
    return published_rules(containers, networks)


def apply(family, rules):
    cmd = "iptables" if family == 4 else "ip6tables"
    # Firewall reloads can remove the chain or empty it without changing Docker.
    try:
        run([cmd, "-w", "-S", "nixos-fw"])
    except (OSError, subprocess.SubprocessError):
        if family == 6 and not rules:
            return
        raise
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
            try:
                subprocess.run([cmd, "-w", "-F", CHAIN], capture_output=True, timeout=20)
            except (OSError, subprocess.SubprocessError):
                pass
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
