#!/usr/bin/env bash
set -euo pipefail

if [[ "${EUID}" -ne 0 ]]; then
  echo "لطفاً با root اجرا کنید: sudo ./uninstall.sh"
  exit 1
fi

APP_DIR="/opt/nexus-vpn"
read -r -p "آیا مطمئن هستید که می‌خواهید NEXUS VPN و داده‌های آن را حذف کنید؟ (yes/no): " CONFIRM
if [[ "${CONFIRM}" != "yes" ]]; then
  echo "حذف لغو شد."
  exit 0
fi

if [[ -f "${APP_DIR}/docker-compose.yml" ]]; then
  docker compose -f "${APP_DIR}/docker-compose.yml" down -v --remove-orphans || true
fi

systemctl stop nexus-agent.service 2>/dev/null || true
systemctl disable nexus-agent.service 2>/dev/null || true
rm -f /etc/systemd/system/nexus-agent.service /usr/local/bin/nexus-agent
rm -rf /etc/nexus-agent "${APP_DIR}"
systemctl daemon-reload

echo "NEXUS VPN با موفقیت حذف شد."