#!/usr/bin/env bash
set -euo pipefail

if [[ "${EUID}" -ne 0 ]]; then
  echo "لطفاً با root اجرا کنید: sudo ./install.sh"
  exit 1
fi

REPO_URL="${NEXUS_REPO_URL:-https://github.com/moharekdavar-boop/nexus-vpn.git}"
SRC_DIR="/tmp/nexus-src"
APP_DIR="/opt/nexus-vpn"

echo "[1/5] نصب پیش‌نیازها (git, curl, docker)..."
apt-get update -y
apt-get install -y ca-certificates curl gnupg jq openssl git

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

echo "[2/5] دریافت سورس از GitHub..."
rm -rf "${SRC_DIR}"
git clone --depth 1 "${REPO_URL}" "${SRC_DIR}"
cd "${SRC_DIR}"

echo "[3/5] ساخت رمزها و کلیدهای امنیتی در .env..."
mkdir -p "${APP_DIR}"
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

echo "[4/5] انتقال فایل‌ها و اجرای کانتینرها..."
cp -r ./migrations ./docker-compose.yml ./Dockerfile ./go.mod ./cmd "${APP_DIR}/"
cd "${APP_DIR}"
docker compose --env-file "${ENV_FILE}" up -d --build

echo "[5/5] بررسی سلامت سرویس..."
for i in {1..20}; do
  if curl -fsS http://127.0.0.1:8080/healthz >/dev/null 2>&1; then
    echo "نصب با موفقیت انجام شد! سرویس روی 127.0.0.1:8080 فعال است."
    exit 0
  fi
  sleep 2
done

echo "سرویس هنوز بالا نیامده؛ لاگ‌ها را ببینید: docker compose -f ${APP_DIR}/docker-compose.yml logs -f"
exit 1