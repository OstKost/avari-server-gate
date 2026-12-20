#!/usr/bin/env bash
# Serve the node's own trusted TLS certificate on TCP/443 for Play2Go nodes.
# This replaces Xray/REALITY so the hoster's port-443 check sees a legitimate
# HTTPS endpoint instead of a closed port or a foreign-domain certificate.
set -euo pipefail
NODE="${1:?usage: setup_https_status.sh <node> <domain>}"
DOMAIN="${2:?usage: setup_https_status.sh <node> <domain>}"
CERT="/etc/cv2/tls/${NODE}/fullchain.pem"
KEY="/etc/cv2/tls/${NODE}/key.pem"
test -s "$CERT"
test -s "$KEY"

export DEBIAN_FRONTEND=noninteractive
if ! command -v nginx >/dev/null 2>&1; then
  apt-get update -qq
  apt-get install -y -qq nginx
fi
systemctl disable --now xray.service 2>/dev/null || true

install -d -m 0755 /var/www/cv2-status
cat > /var/www/cv2-status/index.html <<'HTML'
<!doctype html>
<html lang="en">
<head><meta charset="utf-8"><title>avari.dev</title></head>
<body><h1>avari.dev</h1><p>Service endpoint.</p></body>
</html>
HTML
chmod 0644 /var/www/cv2-status/index.html

cat > /etc/nginx/sites-available/cv2-status <<NGINX
server {
    listen 443 ssl default_server;
    listen [::]:443 ssl default_server;
    server_name ${DOMAIN};
    server_tokens off;

    ssl_certificate ${CERT};
    ssl_certificate_key ${KEY};
    ssl_protocols TLSv1.2 TLSv1.3;
    ssl_session_cache shared:SSL:10m;
    ssl_session_timeout 1d;
    ssl_session_tickets off;

    add_header Strict-Transport-Security "max-age=31536000" always;
    add_header X-Content-Type-Options "nosniff" always;

    root /var/www/cv2-status;
    index index.html;

    location / {
        try_files \$uri \$uri/ =404;
    }
}
NGINX

ln -sfn /etc/nginx/sites-available/cv2-status /etc/nginx/sites-enabled/cv2-status
rm -f /etc/nginx/sites-enabled/default
nginx -t
ufw allow 443/tcp >/dev/null
systemctl enable nginx
systemctl restart nginx
systemctl is-active --quiet nginx
