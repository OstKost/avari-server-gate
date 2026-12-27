#!/usr/bin/env bash
# Exercise AWG Linux IPv6 route capture with a reachable dual-stack underlay.
set -euo pipefail
umask 077
work=$(mktemp -d)
client="awg-ipv6-client-$$"
server="awg-ipv6-server-$$"
cleanup() {
    ip netns del "$client" 2>/dev/null || true
    ip netns del "$server" 2>/dev/null || true
    rm -rf "$work"
}
trap cleanup EXIT
ip netns add "$client"
ip netns add "$server"
ip -n "$client" link add wan type veth peer name wan netns "$server"
for ns in "$client" "$server"; do
    ip -n "$ns" link set lo up
    ip -n "$ns" link set wan up
done
ip -n "$client" addr add 192.0.2.2/24 dev wan
ip -n "$server" addr add 192.0.2.1/24 dev wan
ip -n "$client" addr add 2001:db8:1::2/64 dev wan nodad
ip -n "$server" addr add 2001:db8:1::1/64 dev wan nodad
ip -n "$server" addr add 2001:db8:2::1/128 dev lo nodad
ip -n "$client" -6 route add default via 2001:db8:1::1 dev wan
ping_client() { ip netns exec "$client" ping -n -c1 -W2 "$@"; }

ping_client -6 2001:db8:2::1 >/dev/null
echo 'Dual-stack underlay reached the IPv6 destination'

awg genkey > "$work/server.key"
awg genkey > "$work/client.key"
awg pubkey < "$work/server.key" > "$work/server.pub"
awg pubkey < "$work/client.key" > "$work/client.pub"
ip -n "$server" link add awg0 type amneziawg
ip netns exec "$server" awg set awg0 listen-port 51820 private-key "$work/server.key" \
    peer "$(cat "$work/client.pub")" allowed-ips 10.66.66.32/32
ip -n "$server" addr add 10.66.66.1/24 dev awg0
ip -n "$server" link set awg0 up
{
    printf '[Interface]\nPrivateKey = %s\nAddress = 10.66.66.32/32\nMTU = 1280\n' "$(cat "$work/client.key")"
    printf '[Peer]\nPublicKey = %s\nEndpoint = 192.0.2.1:51820\n' "$(cat "$work/server.pub")"
    printf 'AllowedIPs = 0.0.0.0/0, ::/0\n'
} > "$work/awg0.conf"
ip netns exec "$client" awg-quick up "$work/awg0.conf" >/dev/null
ping_client -4 10.66.66.1 >/dev/null
ip -n "$client" -6 route get 2001:db8:2::1 | grep -qw 'awg0'
if ping_client -6 -I 2001:db8:1::2 2001:db8:2::1 >/dev/null 2>&1; then
    echo 'IPv6 escaped via the underlay' >&2
    exit 1
fi
echo 'AWG carried IPv4 and prevented direct IPv6 egress'
