#!/usr/bin/env bash
set -euo pipefail

if [[ "${EUID}" -ne 0 ]]; then
  echo "لطفاً با root اجرا کنید: sudo ./install-agent.sh"
  exit 1
fi

REPO_URL="${NEXUS_REPO_URL:-https://github.com/YOUR_USERNAME/nexus-vpn.git}"
AGENT_TOKEN="${AGENT_SHARED_TOKEN:-}"
AGENT_PORT="${AGENT_PORT:-9090}"

if [[ ${#AGENT_TOKEN} -lt 24 ]]; then
  echo "خطا: متغیر AGENT_SHARED_TOKEN باید حداقل ۲۴ کاراکتر باشد (همان توکن سرور مرکزی)."
  exit 1
fi

echo "[1/4] نصب پیش‌نیازها..."
apt-get update -y
apt-get install -y curl git ca-certificates

if ! command -v go >/dev/null 2>&1; then
  GO_VER="1.23.2"
  curl -fsSL "https://go.dev/dl/go${GO_VER}.linux-amd64.tar.gz" -o /tmp/go.tar.gz
  rm -rf /usr/local/go && tar -C /usr/local -xzf /tmp/go.tar.gz
  ln -sf /usr/local/go/bin/go /usr/local/bin/go
fi

echo "[2/4] دریافت سورس و کامپایل nexus-agent..."
SRC_DIR="/tmp/nexus-agent-src"
rm -rf "${SRC_DIR}"
git clone --depth 1 "${REPO_URL}" "${SRC_DIR}"
cd "${SRC_DIR}"
CGO_ENABLED=0 GOOS=linux go build -o /usr/local/bin/nexus-agent ./cmd/agent
chmod 755 /usr/local/bin/nexus-agent

echo "[3/4] ساخت فایل تنظیمات و سرویس systemd..."
mkdir -p /etc/nexus-agent
cat > /etc/nexus-agent/agent.env <<EOF
AGENT_PORT=${AGENT_PORT}
AGENT_SHARED_TOKEN=${AGENT_TOKEN}
EOF
chmod 600 /etc/nexus-agent/agent.env

cat > /etc/systemd/system/nexus-agent.service <<EOF
[Unit]
Description=NEXUS VPN Node Agent
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
EnvironmentFile=/etc/nexus-agent/agent.env
ExecStart=/usr/local/bin/nexus-agent
Restart=always
RestartSec=3

[Install]
WantedBy=multi-user.target
EOF

echo "[4/4] فعال‌سازی و اجرای سرویس..."
systemctl daemon-reload
systemctl enable --now nexus-agent.service

if curl -fsS "http://127.0.0.1:${AGENT_PORT}/healthz" >/dev/null 2>&1; then
  echo "Agent با موفقیت روی پورت ${AGENT_PORT} فعال شد."
else
  echo "Agent اجرا شد؛ وضعیت را بررسی کنید: systemctl status nexus-agent"
fi