import unittest

from awg_isolation import isolation_rules
from test_render_configs import fixture_secrets


class IsolationTests(unittest.TestCase):
    def test_isolation_precedes_any_accept(self):
        local, forward = isolation_rules(fixture_secrets())
        self.assertIn('iifname "awg0" oifname "awg0" counter drop', forward)
        self.assertNotIn("accept", forward)
        self.assertIn("ip daddr 10.66.66.1 icmp type echo-request", local)
        self.assertIn("ct direction reply ct state established,related", local)
        self.assertTrue(local.endswith('iifname "awg0" counter drop'))
        for line in (local + "\n" + forward).splitlines():
            self.assertTrue(line.strip().startswith('iifname "awg0" '))

    def test_service_networks_normalized(self):
        secrets = fixture_secrets()
        tunnels = secrets["nodes"]["rivendell"]["cascade"]
        tunnels["hy2"]["bree"]["tun_ip"] = "172.25.0.9/29"
        tunnels["hy2"]["isengard"]["tun_ip"] = "172.25.0.10/29"
        _, forward = isolation_rules(secrets)
        for network in ("10.66.66.0/24", "10.67.0.0/16", "172.25.0.8/29",
                        "172.30.1.0/30", "172.30.2.0/30"):
            self.assertEqual(forward.count(network), 1)
        tunnels["mieru"]["bree"]["tun_ip"] = "invalid"
        with self.assertRaises(ValueError):
            isolation_rules(secrets)


if __name__ == "__main__":
    unittest.main()
