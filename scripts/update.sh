#!/usr/bin/env bash
set -euo pipefail

if [[ "${EUID}" -ne 0 ]]; then
  echo "لطفاً با root اجرا کنید: sudo ./update.sh"
  exit 1
fi

REPO_URL="${NEXUS_REPO_URL:-https://github.com/YOUR_USERNAME/nexus-vpn.git}"
SRC_DIR="/tmp/nexus-update-src"
APP_DIR="/opt/nexus-vpn"
ENV_FILE="${APP_DIR}/.env"

echo "[1/4] دریافت آخرین تغییرات از GitHub..."
rm -rf "${SRC_DIR}"
git clone --depth 1 "${REPO_URL}" "${SRC_DIR}"
cd "${SRC_DIR}"

echo "[2/4] همگام‌سازی فایل‌های پروژه در ${APP_DIR}..."
rm -rf "${APP_DIR}/cmd" "${APP_DIR}/internal" "${APP_DIR}/migrations" "${APP_DIR}/web" "${APP_DIR}/scripts"
cp -r ./cmd ./internal ./migrations ./web ./scripts ./docker-compose.yml ./Dockerfile ./Caddyfile ./go.mod "${APP_DIR}/"
[[ -f ./go.sum ]] && cp ./go.sum "${APP_DIR}/"

echo "[3/4] بیلد مجدد و راه‌اندازی کانتینرها..."
cd "${APP_DIR}"
docker compose --env-file "${ENV_FILE}" up -d --build

echo "[4/4] بررسی سلامت سرویس..."
for i in {1..20}; do
  if curl -fsS http://127.0.0.1:8080/healthz >/dev/null 2>&1; then
    echo "به‌روزرسانی با موفقیت انجام شد و سرویس آنلاین است."
    exit 0
  fi
  sleep 2
done

echo "سرویس پس از آپدیت هنوز آماده نشده؛ لاگ‌ها را ببینید: docker compose -f ${APP_DIR}/docker-compose.yml logs -f"
exit 1