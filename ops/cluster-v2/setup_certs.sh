#!/usr/bin/env bash
set -euo pipefail
NODE="$1"
install -d -m 0750 -o root -g root "/etc/cv2/tls/$NODE"
install -m 0644 -o root -g root "/opt/acme/data/${NODE}.avari.dev_ecc/fullchain.cer" "/etc/cv2/tls/$NODE/fullchain.pem"
install -m 0640 -o root -g cv2-cert "/opt/acme/data/${NODE}.avari.dev_ecc/${NODE}.avari.dev.key" "/etc/cv2/tls/$NODE/key.pem"
