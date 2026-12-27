"""Generate client isolation rules for the inet avari_awg_guard chains."""
from ipaddress import IPv4Network, collapse_addresses


def isolation_rules(secrets):
    # Keep service addresses inaccessible even when policy routing selects an
    # upstream instead of the local connected route to another client.
    protected = [IPv4Network("10.66.66.0/24"), IPv4Network("10.67.0.0/16")]
    for node in secrets["nodes"].values():
        for exits in node.get("cascade", {}).values():
            for tunnel in exits.values():
                protected.append(IPv4Network(tunnel["tun_ip"], strict=False))
    networks = ", ".join(str(net) for net in collapse_addresses(protected))
    local = """    iifname "awg0" ip daddr 10.66.66.1 icmp type echo-request counter accept
    iifname "awg0" ct direction reply ct state established,related accept
    iifname "awg0" counter drop"""
    forward = f"""    iifname "awg0" oifname "awg0" counter drop
    iifname "awg0" ip daddr {{ {networks} }} counter drop"""
    return local, forward
