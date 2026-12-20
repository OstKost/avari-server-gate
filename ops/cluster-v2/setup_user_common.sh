#!/usr/bin/env bash
set -euo pipefail
ROLE="${1:?entry|exit}"
NODE="${2:?node}"
DOMAIN="${3:?domain}"

ensure_group_gid() { getent group "$1" >/dev/null || groupadd -r -g "$2" "$1"; }
ensure_user_uid() {
  local u="$1" uid="$2" gid="$3" home="$4"
  ensure_group_gid "$u" "$gid"
  if ! id "$u" >/dev/null 2>&1; then useradd -r -u "$uid" -g "$gid" -M -d "$home" -s /usr/sbin/nologin "$u"; fi
  install -d -m 0750 -o "$u" -g "$u" "$home"
}
ensure_user() {
  local u="$1"
  getent group "$u" >/dev/null || groupadd -r "$u"
  if ! id "$u" >/dev/null 2>&1; then useradd -r -g "$u" -M -s /usr/sbin/nologin "$u"; fi
}
getent group cv2-cert >/dev/null || groupadd -r cv2-cert
ensure_user hysteria
if [ "${HAS_VLESS:-0}" = "1" ]; then ensure_user xray; fi
ensure_user cv2egress
if [ "$ROLE" = entry ]; then
  ensure_user_uid cv2mc 9100 9100 /var/lib/cv2-mieru-cascade
  ensure_user_uid cv2hc 9200 9200 /var/lib/cv2-hysteria-cascade
  ensure_user_uid cv2mn 9101 9101 /var/lib/cv2-mieru-narsil
  ensure_user_uid cv2mb 9102 9102 /var/lib/cv2-mieru-bree
  ensure_user_uid cv2mf 9103 9103 /var/lib/cv2-mieru-fangorn
  ensure_user_uid cv2ma 9104 9104 /var/lib/cv2-mieru-angmar
  ensure_user_uid cv2hn 9201 9201 /var/lib/cv2-hysteria-narsil
  ensure_user_uid cv2hb 9202 9202 /var/lib/cv2-hysteria-bree
  ensure_user_uid cv2hf 9203 9203 /var/lib/cv2-hysteria-fangorn
  ensure_user_uid cv2ha 9204 9204 /var/lib/cv2-hysteria-angmar
  for u in hysteria cv2hc cv2hn cv2hb cv2hf cv2ha; do usermod -aG cv2-cert "$u"; done
else
  ensure_user_uid cv2hsvc 9210 9210 /var/lib/cv2-hysteria-service
  for u in hysteria cv2hsvc; do usermod -aG cv2-cert "$u"; done
fi
usermod -aG cv2-cert hysteria
