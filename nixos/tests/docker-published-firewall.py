import importlib.util
import pathlib
import subprocess
import unittest
from unittest.mock import patch

spec = importlib.util.spec_from_file_location(
    "firewall", pathlib.Path(__file__).parents[1] / "modules/docker-published-firewall.py")
fw = importlib.util.module_from_spec(spec)
spec.loader.exec_module(fw)


class PublishedFirewallTests(unittest.TestCase):
    networks = [
        {"Name": "bridge", "Id": "a" * 64, "Driver": "bridge", "Options": {}},
        {"Name": "app", "Id": "b" * 64, "Driver": "bridge", "Options": {}},
        {"Name": "custom", "Driver": "bridge", "Options": {"com.docker.network.bridge.name": "appbr"}},
        {"Name": "host", "Driver": "host"},
    ]

    def rules(self, ports, attached=None):
        net_settings = {"Ports": ports}
        if attached is not None:
            net_settings["Networks"] = attached
        return fw.published_rules([{"NetworkSettings": net_settings}], self.networks)

    def test_published_ports_reachable_from_every_docker_bridge(self):
        rules = self.rules({"8080/tcp": [{"HostIp": "0.0.0.0", "HostPort": "28080"}]})
        self.assertEqual({r[1] for r in rules[4]}, {"docker0", "br-bbbbbbbbbbbb", "appbr"})
        self.assertTrue(all(r[r.index("--dport") + 1] == "28080" for r in rules[4]))
        self.assertEqual(rules[6], [])

    def test_loopback_and_unpublished_ports_stay_closed(self):
        self.assertEqual(self.rules({
            "8080/tcp": None,
            "9000/tcp": [{"HostIp": "127.0.0.1", "HostPort": "9000"},
                         {"HostIp": "::1", "HostPort": "9000"}],
        }), {4: [], 6: []})

    def test_bound_address_udp_and_ipv6_are_preserved(self):
        rules = self.rules({"53/udp": [{"HostIp": "10.10.10.10", "HostPort": "5353"},
                                     {"HostIp": "::", "HostPort": "5353"}]})
        self.assertTrue(all(r[r.index("-d") + 1] == "10.10.10.10" for r in rules[4]))
        self.assertTrue(all("udp" in r and "-d" not in r for r in rules[6]))

    def test_empty_host_ip_and_malformed_entries(self):
        rules = self.rules({
            "8080/tcp": [
                {"HostIp": "", "HostPort": "18080"},
                {"HostIp": "not-an-ip", "HostPort": "18081"},
                {"HostIp": "0.0.0.0", "HostPort": "bad"},
                {"HostIp": "0.0.0.0", "HostPort": "0"},
                {"HostIp": "0.0.0.0"},
            ]
        })
        self.assertEqual({r[r.index("--dport") + 1] for r in rules[4]}, {"18080"})
        self.assertEqual({r[1] for r in rules[4]}, {"docker0", "br-bbbbbbbbbbbb", "appbr"})
        self.assertEqual(rules[6], [])

    def test_scoped_to_attached_container_bridges(self):
        rules = self.rules(
            {"8080/tcp": [{"HostIp": "0.0.0.0", "HostPort": "28080"}]},
            attached={"app": {"NetworkID": "b" * 64}},
        )
        self.assertEqual({r[1] for r in rules[4]}, {"br-bbbbbbbbbbbb"})
        # Matching via NetworkID even if the map key differs.
        rules_by_id = self.rules(
            {"8080/tcp": [{"HostIp": "0.0.0.0", "HostPort": "28080"}]},
            attached={"alias-name": {"NetworkID": "a" * 64}},
        )
        self.assertEqual({r[1] for r in rules_by_id[4]}, {"docker0"})
        # Container attached only to non-bridge network gets no bridge rules.
        self.assertEqual(
            self.rules(
                {"8080/tcp": [{"HostIp": "0.0.0.0", "HostPort": "28080"}]},
                attached={"host": {"NetworkID": "c" * 64}},
            ),
            {4: [], 6: []},
        )

    def test_flush_ignores_missing_chain_errors(self):
        with patch.object(fw.sys, "argv", ["fw", "--flush"]), patch.object(
                fw.subprocess, "run", side_effect=subprocess.CalledProcessError(1, "iptables")):
            fw.main()

    def test_stop_removes_rules_and_firewall_reload_rebuilds_them(self):
        rule = self.rules({"8080/tcp": [{"HostIp": "0.0.0.0", "HostPort": "28080"}]})[4][0]
        existing = "-N " + fw.CHAIN + "\n-A " + fw.CHAIN + " " + fw.shlex.join(rule) + "\n"
        # Empty desired snapshot removes a stopped container's permission.
        with patch.object(fw, "run", side_effect=["", existing, ""]) as run, patch.object(
                fw.subprocess, "run", return_value=subprocess.CompletedProcess([], 0)):
            fw.apply(4, [])
            payload = run.call_args_list[2].kwargs["input"]
            self.assertIn("-F " + fw.CHAIN, payload)
            self.assertNotIn("28080", payload)
        # Canonical iptables -S prints -d <ip>/32 BEFORE -i <bridge>; ensure no reload churn.
        bound_rule = self.rules({"53/udp": [{"HostIp": "10.10.10.10", "HostPort": "5353"}]})[4][0]
        self.assertEqual(bound_rule[:4], ["-d", "10.10.10.10", "-i", "appbr"])
        canonical_existing = (
            "-N " + fw.CHAIN + "\n"
            + "-A " + fw.CHAIN + " -d 10.10.10.10/32 -i appbr -p udp -m udp --dport 5353 -m addrtype --dst-type LOCAL -j nixos-fw-accept\n"
        )
        with patch.object(fw, "run", side_effect=["", canonical_existing]) as run, patch.object(
                fw.subprocess, "run", return_value=subprocess.CompletedProcess([], 0)):
            fw.apply(4, [bound_rule])
            self.assertEqual(len(run.call_args_list), 2)

        # An emptied chain after firewall reload must be rebuilt even if Docker is unchanged.
        with patch.object(fw, "run", side_effect=["", "-N " + fw.CHAIN + "\n", ""]) as run, patch.object(
                fw.subprocess, "run", return_value=subprocess.CompletedProcess([], 0)):
            fw.apply(4, [rule])
            self.assertIn("28080", run.call_args_list[2].kwargs["input"])


if __name__ == "__main__":
    unittest.main()
