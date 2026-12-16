#!/usr/bin/env bash
set -euo pipefail

if [[ "${EUID}" -ne 0 ]]; then
  echo "لطفاً با root اجرا کنید: sudo ./backup-restore.sh <backup|restore> [file.tar.gz]"
  exit 1
fi

APP_DIR="/opt/nexus-vpn"
ENV_FILE="${APP_DIR}/.env"
BACKUP_DIR="/var/backups/nexus-vpn"
ACTION="${1:-backup}"

if [[ ! -f "${ENV_FILE}" ]]; then
  echo "فایل ${ENV_FILE} پیدا نشد."
  exit 1
fi

set -a
source "${ENV_FILE}"
set +a

mkdir -p "${BACKUP_DIR}"

case "${ACTION}" in
  backup)
    TS="$(date +%Y%m%d-%H%M%S)"
    TMP_DIR="/tmp/nexus-backup-${TS}"
    OUT_ARCHIVE="${BACKUP_DIR}/nexus-backup-${TS}.tar.gz"
    mkdir -p "${TMP_DIR}"

    echo "[1/3] گرفتن دامپ PostgreSQL..."
    docker compose -f "${APP_DIR}/docker-compose.yml" --env-file "${ENV_FILE}" exec -T \
      -e PGPASSWORD="${DB_PASSWORD}" \
      postgres pg_dump -U nexus -d nexus_vpn > "${TMP_DIR}/db.sql"

    echo "[2/3] کپی فایل‌های حساس و پیکربندی..."
    cp "${ENV_FILE}" "${TMP_DIR}/.env.bak"
    [[ -f "${APP_DIR}/Caddyfile" ]] && cp "${APP_DIR}/Caddyfile" "${TMP_DIR}/Caddyfile.bak"

    echo "[3/3] فشرده‌سازی فایل پشتیبان..."
    tar -czf "${OUT_ARCHIVE}" -C "${TMP_DIR}" .
    rm -rf "${TMP_DIR}"
    chmod 600 "${OUT_ARCHIVE}"
    echo "پشتیبان با موفقیت ساخته شد: ${OUT_ARCHIVE}"
    ;;

  restore)
    ARCHIVE_PATH="${2:-}"
    if [[ -z "${ARCHIVE_PATH}" || ! -f "${ARCHIVE_PATH}" ]]; then
      echo "مسیر فایل بکاپ معتبر نیست. مثال: sudo ./backup-restore.sh restore /var/backups/nexus-vpn/nexus-backup-xxx.tar.gz"
      exit 1
    fi

    TMP_DIR="/tmp/nexus-restore-$$"
    mkdir -p "${TMP_DIR}"
    tar -xzf "${ARCHIVE_PATH}" -C "${TMP_DIR}"

    echo "[1/3] بازیابی .env و Caddyfile در صورت وجود..."
    if [[ -f "${TMP_DIR}/.env.bak" ]]; then
      cp "${TMP_DIR}/.env.bak" "${ENV_FILE}"
      chmod 600 "${ENV_FILE}"
    fi
    if [[ -f "${TMP_DIR}/Caddyfile.bak" ]]; then
      cp "${TMP_DIR}/Caddyfile.bak" "${APP_DIR}/Caddyfile"
    fi

    echo "[2/3] اطمینان از اجرای سرویس postgres..."
    docker compose -f "${APP_DIR}/docker-compose.yml" --env-file "${ENV_FILE}" up -d postgres
    sleep 4

    echo "[3/3] بازیابی دیتابیس..."
    set -a
    source "${ENV_FILE}"
    set +a
    docker compose -f "${APP_DIR}/docker-compose.yml" --env-file "${ENV_FILE}" exec -T \
      -e PGPASSWORD="${DB_PASSWORD}" \
      psql -U nexus -d nexus_vpn < "${TMP_DIR}/db.sql"

    rm -rf "${TMP_DIR}"
    docker compose -f "${APP_DIR}/docker-compose.yml" --env-file "${ENV_FILE}" up -d
    echo "بازیابی با موفقیت انجام شد."
    ;;

  *)
    echo "کاربرد: sudo ./backup-restore.sh backup | restore <archive.tar.gz>"
    exit 1
    ;;
esac