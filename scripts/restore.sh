#!/usr/bin/env bash
set -euo pipefail

# Pemulihan kantordrive dari backup.
# Contoh penggunaan:
#   sudo BACKUP_SRC=/mnt/backup/kantordrive ./scripts/restore.sh

if [[ "${EUID}" -ne 0 ]]; then
  echo "Harap jalankan script ini sebagai root (sudo)." >&2
  exit 1
fi

CONF_FILE="${CONF_FILE:-/etc/kantordrive/config.env}"
if [[ -f "${CONF_FILE}" ]]; then
  # shellcheck disable=SC1090
  source "${CONF_FILE}"
fi

APP_USER="${APP_USER:-kantordrive}"
DATA_DIR="${KANTORDRIVE_DATA_DIR:-/mnt/kantordrive/data}"
DB_PATH="${KANTORDRIVE_DB_PATH:-/var/lib/kantordrive/kantordrive.db}"
HEALTH_URL="${HEALTH_URL:-http://${KANTORDRIVE_LISTEN:-127.0.0.1:8080}/health}"
BACKUP_SRC="${BACKUP_SRC:-${1:-}}"

if [[ -z "${BACKUP_SRC}" ]]; then
  echo "Penggunaan: sudo BACKUP_SRC=/path/ke/backup ./scripts/restore.sh" >&2
  exit 1
fi

echo "PERINGATAN: Database dan file di ${DATA_DIR} akan ditimpa dari ${BACKUP_SRC}."
read -r -p "Lanjutkan pemulihan? (ketik YA untuk lanjut): " CONFIRM
if [[ "${CONFIRM}" != "YA" ]]; then
  echo "Pemulihan dibatalkan."
  exit 0
fi

echo "[1/4] Menghentikan kantordrive.service..."
systemctl stop kantordrive.service || true

echo "[2/4] Memulihkan database SQLite..."
mkdir -p "$(dirname "${DB_PATH}")"
if [[ "${BACKUP_SRC}" == *:* ]]; then
  rsync -az "${BACKUP_SRC}/db/latest.db" "${DB_PATH}"
else
  cp -a "${BACKUP_SRC}/db/latest.db" "${DB_PATH}"
fi
chown "${APP_USER}:${APP_USER}" "${DB_PATH}"
rm -f "${DB_PATH}-wal" "${DB_PATH}-shm"

echo "[3/4] Memulihkan file pengguna..."
mkdir -p "${DATA_DIR}"
if [[ "${BACKUP_SRC}" == *:* ]]; then
  rsync -az --delete "${BACKUP_SRC}/files/" "${DATA_DIR}/"
else
  rsync -a --delete "${BACKUP_SRC}/files/" "${DATA_DIR}/"
fi
chown -R "${APP_USER}:${APP_USER}" "${DATA_DIR}"

echo "[4/4] Menjalankan ulang kantordrive.service..."
systemctl start kantordrive.service
sleep 3
if curl -fsS --max-time 5 "${HEALTH_URL}"; then
  echo ""
  echo "Pemulihan selesai dan layanan sehat!"
else
  echo "Peringatan: /health belum merespons, periksa log: journalctl -u kantordrive.service -n 50" >&2
  exit 1
fi
