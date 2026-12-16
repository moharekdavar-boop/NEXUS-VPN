#!/usr/bin/env bash
set -euo pipefail

if [[ "${EUID}" -ne 0 ]]; then
  echo "لطفاً اسکریپت را با دسترسی root اجرا کنید (sudo ./install.sh)"
  exit 1
fi

APP_DIR="/opt/nexus-vpn"
mkdir -p "${APP_DIR}"

echo "[1/4] نصب پیش‌نیازهای سیستم روی Ubuntu..."
apt-get update -y
apt-get install -y ca-certificates curl gnupg jq openssl

if ! command -v docker >/dev/null 2>&1; then
  install -m 0755 -d /etc/apt/keyrings
  curl -fsSL https://download.docker.com/linux/ubuntu/gpg | gpg --dearmor -o /etc/apt/keyrings/docker.gpg
  chmod a+r /etc/apt/keyrings/docker.gpg
  echo \
    "deb [arch=$(dpkg --print-architecture) signed-by=/etc/apt/keyrings/docker.gpg] https://download.docker.com/linux/ubuntu \
    $(. /etc/os-release && echo "${VERSION_CODENAME}") stable" \
    > /etc/apt/sources.list.d/docker.list
  apt-get update -y
  apt-get install -y docker-ce docker-ce-cli containerd.io docker-compose-plugin
fi

echo "[2/4] تولید متغیرهای امنیتی در .env..."
ENV_FILE="${APP_DIR}/.env"
if [[ ! -f "${ENV_FILE}" ]]; then
  DB_PASS="$(openssl rand -hex 20)"
  JWT_SEC="$(openssl rand -hex 32)"
  AGENT_TOK="$(openssl rand -hex 32)"
  cat > "${ENV_FILE}" <<EOF
DB_PASSWORD=${DB_PASS}
JWT_SECRET=${JWT_SEC}
AGENT_SHARED_TOKEN=${AGENT_TOK}
EOF
  chmod 600 "${ENV_FILE}"
fi

cp -r ./migrations ./docker-compose.yml ./Dockerfile ./go.mod ./cmd "${APP_DIR}/"
cd "${APP_DIR}"

echo "[3/4] ساخت و راه‌اندازی سرویس‌های NEXUS VPN..."
docker compose --env-file "${ENV_FILE}" up -d --build

echo "[4/4] بررسی سلامت سرویس..."
for i in {1..15}; do
  if curl -fsS http://127.0.0.1:8080/healthz >/dev/null 2>&1; then
    echo "نصب با موفقیت انجام شد و NEXUS VPN روی 127.0.0.1:8080 در حال اجراست."
    exit 0
  fi
  sleep 2
done

echo "سرویس هنوز آماده نشده است؛ لاگ‌ها را بررسی کنید: docker compose logs -f"
exit 1