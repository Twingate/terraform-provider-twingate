#!/bin/bash
set -eo pipefail

GATEWAY_DIR="/etc/gateway"
BINARY_URL="https://github.com/Twingate/gateway/releases/latest/download/gateway_Linux_x86_64.tar.gz"

mkdir -p "$GATEWAY_DIR"

# Write the Vault CA cert from instance metadata so the Gateway can verify Vault's TLS certificate
curl -sf -H "Metadata-Flavor: Google" \
  http://metadata.google.internal/computeMetadata/v1/instance/attributes/vault-ca-cert \
  > /etc/ssl/vault-ca.crt

# Write config.yaml from metadata
curl -sf -H "Metadata-Flavor: Google" \
  http://metadata.google.internal/computeMetadata/v1/instance/attributes/gateway-config \
  > "$GATEWAY_DIR/config.yaml"

# Download and extract the gateway binary
curl -sfL "$BINARY_URL" | tar xz -C "$GATEWAY_DIR"

# Create systemd service
cat > /etc/systemd/system/gateway.service <<EOF
[Unit]
Description=Twingate Gateway
After=network.target

[Service]
ExecStart=$GATEWAY_DIR/gateway start --config $GATEWAY_DIR/config.yaml
Restart=always
RestartSec=5

[Install]
WantedBy=multi-user.target
EOF

systemctl daemon-reload
systemctl enable --now gateway
