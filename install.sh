#!/usr/bin/env bash
set -euo pipefail

if [[ "${EUID}" -ne 0 ]]; then
  echo "لطفاً با root اجرا کنید: sudo ./install.sh"
  exit 1
fi

REPO_URL="${NEXUS_REPO_URL:-https://github.com/moharekdavar-boop/nexus-vpn.git}"
SRC_DIR="/tmp/nexus-src"
APP_DIR="/opt/nexus-vpn"

echo "[1/6] نصب پیش‌نیازها..."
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

echo "[2/6] دریافت سورس از GitHub..."
rm -rf "${SRC_DIR}"
git clone --depth 1 "${REPO_URL}" "${SRC_DIR}"
cd "${SRC_DIR}"

echo "[3/6] ساخت متغیرهای محیطی در .env..."
mkdir -p "${APP_DIR}"
ENV_FILE="${APP_DIR}/.env"
if [[ ! -f "${ENV_FILE}" ]]; then
  DB_PASS="$(openssl rand -hex 20)"
  JWT_SEC="$(openssl rand -hex 32)"
  AGENT_TOK="$(openssl rand -hex 32)"
  ADMIN_PASS_GEN="$(openssl rand -base64 14)"
  cat > "${ENV_FILE}" <<EOF
DB_PASSWORD=${DB_PASS}
JWT_SECRET=${JWT_SEC}
AGENT_SHARED_TOKEN=${AGENT_TOK}
PANEL_DOMAIN=:80
TELEGRAM_BOT_TOKEN=
TELEGRAM_ADMIN_ID=0
INITIAL_ADMIN_USER=admin
INITIAL_ADMIN_PASS=${ADMIN_PASS_GEN}
EOF
  chmod 600 "${ENV_FILE}"
fi

echo "[4/6] کپی فایل‌ها و اجرای کانتینرها..."
rm -rf "${APP_DIR}/cmd" "${APP_DIR}/internal" "${APP_DIR}/migrations" "${APP_DIR}/web" "${APP_DIR}/scripts"
cp -r ./cmd ./internal ./migrations ./web ./scripts ./docker-compose.yml ./Dockerfile ./Caddyfile ./go.mod "${APP_DIR}/"
[[ -f ./go.sum ]] && cp ./go.sum "${APP_DIR}/"

cd "${APP_DIR}"
docker compose --env-file "${ENV_FILE}" up -d --build

echo "[5/6] ایجاد حساب ادمین اولیه..."
set -a
source "${ENV_FILE}"
set +a
docker compose --env-file "${ENV_FILE}" exec -T \
  -e ADMIN_USER="${INITIAL_ADMIN_USER:-admin}" \
  -e ADMIN_PASS="${INITIAL_ADMIN_PASS}" \
  nexus-server /usr/local/bin/nexus-seed-admin

echo "[6/6] بررسی سلامت سرویس..."
for i in {1..20}; do
  if curl -fsS http://127.0.0.1:8080/healthz >/dev/null 2>&1; then
    echo "=========================================="
    echo "نصب NEXUS VPN با موفقیت کامل شد!"
    echo "نام کاربری ادمین: ${INITIAL_ADMIN_USER:-admin}"
    echo "رمز عبور ادمین: ${INITIAL_ADMIN_PASS}"
    echo "توکن ارتباط نودها (AGENT_SHARED_TOKEN): ${AGENT_SHARED_TOKEN}"
    echo "=========================================="
    exit 0
  fi
  sleep 2
done

echo "سرویس هنوز آماده نشده؛ لاگ‌ها را بررسی کنید: docker compose -f ${APP_DIR}/docker-compose.yml logs -f"
exit 1