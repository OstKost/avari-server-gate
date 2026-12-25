#!/usr/bin/env bash
# Issue/renew node TLS certificate and serve the static node-site stub over HTTPS on 443.
set -euo pipefail
NODE="${1:?node}"
DOMAIN="${2:?domain}"
export PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
CERT_DIR="/etc/avari-cascade/tls/$NODE"
WEB_ROOT="/var/www/avari-node-site"
ACME="$HOME/.acme.sh/acme.sh"

ensure_group() { getent group "$1" >/dev/null || groupadd -r "$1"; }
ensure_group avari-cert
install -d -m 0750 -o root -g avari-cert "$CERT_DIR"

if [ ! -s "$CERT_DIR/fullchain.pem" ] || [ ! -s "$CERT_DIR/key.pem" ] || ! openssl x509 -in "$CERT_DIR/fullchain.pem" -checkend 1209600 -noout >/dev/null 2>&1; then
  if [ ! -x "$ACME" ]; then
    ok=0
    for attempt in 1 2 3; do
      rm -rf "$HOME/.acme.sh"
      if curl -fsSL --retry 3 --retry-all-errors --connect-timeout 15 --max-time 120 https://get.acme.sh -o /root/get-acme.sh && bash /root/get-acme.sh email=admin@avari.dev; then
        ok=1; break
      fi
      sleep 5
    done
    [ "$ok" = "1" ] && [ -x "$ACME" ] || { echo "acme.sh install failed" >&2; exit 1; }
    rm -f /root/get-acme.sh
  fi
  "$ACME" --set-default-ca --server letsencrypt >/dev/null
  systemctl stop nginx 2>/dev/null || true
  # Ensure port 80 is free for HTTP-01 standalone validation.
  "$ACME" --issue --standalone -d "$DOMAIN" -k ec-256 --force
  "$ACME" --install-cert -d "$DOMAIN" --ecc \
    --fullchain-file "$CERT_DIR/fullchain.pem" --key-file "$CERT_DIR/key.pem" \
    --reloadcmd "chgrp avari-cert $CERT_DIR/fullchain.pem $CERT_DIR/key.pem; chmod 0644 $CERT_DIR/fullchain.pem; chmod 0640 $CERT_DIR/key.pem; systemctl reload nginx 2>/dev/null || true; systemctl try-restart avari-hysteria-direct.service avari-hysteria-service.service avari-hysteria-cascade.service 2>/dev/null || true"
  chgrp avari-cert "$CERT_DIR/fullchain.pem" "$CERT_DIR/key.pem"
  chmod 0644 "$CERT_DIR/fullchain.pem"
  chmod 0640 "$CERT_DIR/key.pem"
fi

install -d -m 0755 "$WEB_ROOT"
if [ -f /root/avari-deploy/node-site-index.html ]; then
  install -m 0644 /root/avari-deploy/node-site-index.html "$WEB_ROOT/index.html"
fi
cat > /etc/nginx/sites-available/avari-node-site <<NGINX
server {
    listen 443 ssl default_server;
    listen [::]:443 ssl default_server;
    server_name ${DOMAIN};
    server_tokens off;
    ssl_certificate ${CERT_DIR}/fullchain.pem;
    ssl_certificate_key ${CERT_DIR}/key.pem;
    ssl_protocols TLSv1.2 TLSv1.3;
    ssl_session_cache shared:SSL:10m;
    ssl_session_timeout 1d;
    ssl_session_tickets off;
    add_header Strict-Transport-Security "max-age=31536000" always;
    add_header X-Content-Type-Options "nosniff" always;
    root ${WEB_ROOT};
    index index.html;
    location = /tma {
        return 302 https://cp.avari.dev/tma\$is_args\$args;
    }
    location ^~ /tma/ {
        return 302 https://cp.avari.dev/tma\$is_args\$args;
    }
    location / {
        try_files \$uri \$uri/ =404;
    }
}
NGINX
ln -sfn /etc/nginx/sites-available/avari-node-site /etc/nginx/sites-enabled/avari-node-site
rm -f /etc/nginx/sites-enabled/default
nginx -t
systemctl enable nginx >/dev/null
systemctl restart nginx
systemctl is-active --quiet nginx
