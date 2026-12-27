"""Client safety rules independent of the split and NAT table lifetimes."""
from awg_isolation import isolation_rules


def render_guard(write, node, secrets, wan, upstream, source, mark):
    local, forward = isolation_rules(secrets)
    if source:
        if not upstream:
            raise ValueError("Entry requires AWG upstream interfaces")
        selector = f'iifname "awg0" ip saddr {source}'
        tunnels = ", ".join(f'"{iface}"' for iface in upstream)
        forward += f"""
    {selector} oifname "{wan}" meta mark {mark} counter accept
    {selector} oifname {{ {tunnels} }} counter accept
    {selector} counter drop"""
    # All commands form a single transaction. 'add' tolerates an existing table.
    rules = f"""add table inet avari_awg_guard
delete table inet avari_awg_guard
table inet avari_awg_guard {{
  chain input {{
    type filter hook input priority -30; policy accept;
{local}
  }}
  chain forward {{
    type filter hook forward priority -30; policy accept;
{forward}
  }}
}}
"""
    write(node, "/etc/avari-cascade/awg-guard.nft", rules)
    write(node, "/etc/systemd/system/avari-awg-guard.service", """[Unit]
Description=Avari AWG client isolation and cascade protection
After=nftables.service
Before=awg-quick@awg0.service

[Service]
Type=oneshot
RemainAfterExit=yes
ExecStartPre=/usr/sbin/nft -c -f /etc/avari-cascade/awg-guard.nft
ExecStart=/usr/sbin/nft -f /etc/avari-cascade/awg-guard.nft
ExecReload=/usr/sbin/nft -c -f /etc/avari-cascade/awg-guard.nft
ExecReload=/usr/sbin/nft -f /etc/avari-cascade/awg-guard.nft

[Install]
WantedBy=multi-user.target
""", 0o644)
    write(node, "/etc/systemd/system/awg-quick@awg0.service.d/guard.conf", """[Unit]
Requires=avari-awg-guard.service
After=avari-awg-guard.service
""", 0o644)
