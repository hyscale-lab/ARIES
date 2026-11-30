#!/usr/bin/env bash
# Install cube-exporter.py on a CubeSandbox node as the systemd service
# aries-cube-exporter, listening on PORT (default 9464). Run on the Cube node.
set -euo pipefail

port=${1:-9464}
here=$(cd "$(dirname "$0")" && pwd)

sudo install -m 0755 "$here/cube-exporter.py" /usr/local/bin/aries-cube-exporter
sudo tee /etc/systemd/system/aries-cube-exporter.service >/dev/null <<EOF
[Unit]
Description=ARIES per-sandbox CPU and memory for CubeSandbox
After=network-online.target

[Service]
ExecStart=/usr/bin/python3 /usr/local/bin/aries-cube-exporter --port $port
Restart=on-failure
DynamicUser=yes

[Install]
WantedBy=multi-user.target
EOF
sudo systemctl daemon-reload
sudo systemctl enable --now aries-cube-exporter
for _ in 1 2 3 4 5 6 7 8 9 10; do
  curl -fsS "http://127.0.0.1:$port/metrics" >/dev/null 2>&1 && break
  sleep 0.5
done
curl -fsS "http://127.0.0.1:$port/metrics" >/dev/null
echo "aries-cube-exporter serving http://$(hostname -f):$port/metrics"
