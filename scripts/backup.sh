#!/usr/bin/env bash
set -euo pipefail

# Backup harian kantordrive (database SQLite + file pengguna).
# File yang terhapus di sumber tetap disimpan selama 30 hari di folder deleted/<tanggal>.
# Contoh penggunaan (disk lokal atau tujuan SSH):
#   BACKUP_DEST=/mnt/backup-disk/kantordrive ./scripts/backup.sh
#   BACKUP_DEST=backup@192.168.1.50:/srv/backup/kantordrive ./scripts/backup.sh

CONF_FILE="${CONF_FILE:-/etc/kantordrive/config.env}"
if [[ -f "${CONF_FILE}" ]]; then
  # shellcheck disable=SC1090
  source "${CONF_FILE}"
fi

DATA_DIR="${KANTORDRIVE_DATA_DIR:-/mnt/kantordrive/data}"
DB_PATH="${KANTORDRIVE_DB_PATH:-/var/lib/kantordrive/kantordrive.db}"
STATUS_FILE="${KANTORDRIVE_BACKUP_STATUS:-/var/lib/kantordrive/backup_status.json}"
BACKUP_DEST="${BACKUP_DEST:-/mnt/backup/kantordrive}"
RETENTION_DAYS="${RETENTION_DAYS:-30}"
APP_USER="${APP_USER:-kantordrive}"

TODAY="$(date -u +%Y-%m-%d)"
NOW_ISO="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
TMP_DB="$(mktemp --suffix=.db)"
trap 'rm -f "${TMP_DB}"' EXIT

write_status() {
  local st="$1"
  local msg="$2"
  mkdir -p "$(dirname "${STATUS_FILE}")"
  cat > "${STATUS_FILE}" <<EOF
{"status":"${st}","timestamp":"${NOW_ISO}","destination":"${BACKUP_DEST}","message":"${msg}"}
EOF
  chown "${APP_USER}:${APP_USER}" "${STATUS_FILE}" 2>/dev/null || true
}

# 1. Buat snapshot konsisten database SQLite
if [[ -f "${DB_PATH}" ]]; then
  if command -v sqlite3 >/dev/null 2>&1; then
    sqlite3 "${DB_PATH}" ".backup '${TMP_DB}'"
  else
    cp -a "${DB_PATH}" "${TMP_DB}"
  fi
else
  write_status "error" "Database tidak ditemukan di ${DB_PATH}"
  exit 1
fi

# 2. Kirim database dan file (lokal atau remote via SSH)
if [[ "${BACKUP_DEST}" == *:* ]]; then
  # Remote SSH target (user@host:/path)
  SSH_HOST="${BACKUP_DEST%%:*}"
  REMOTE_PATH="${BACKUP_DEST#*:}"
  ssh "${SSH_HOST}" "mkdir -p '${REMOTE_PATH}/files' '${REMOTE_PATH}/db' '${REMOTE_PATH}/deleted/${TODAY}'"
  rsync -az "${TMP_DB}" "${SSH_HOST}:${REMOTE_PATH}/db/kantordrive-${TODAY}.db"
  rsync -az "${TMP_DB}" "${SSH_HOST}:${REMOTE_PATH}/db/latest.db"
  rsync -az --delete --backup --backup-dir="${REMOTE_PATH}/deleted/${TODAY}" "${DATA_DIR}/" "${SSH_HOST}:${REMOTE_PATH}/files/"
  # Hapus snapshot deleted yang lebih lama dari 30 hari
  ssh "${SSH_HOST}" "find '${REMOTE_PATH}/deleted' -mindepth 1 -maxdepth 1 -type d -mtime +${RETENTION_DAYS} -exec rm -rf {} +"
  ssh "${SSH_HOST}" "find '${REMOTE_PATH}/db' -name 'kantordrive-*.db' -type f -mtime +${RETENTION_DAYS} -delete"
else
  # Local disk target
  mkdir -p "${BACKUP_DEST}/files" "${BACKUP_DEST}/db" "${BACKUP_DEST}/deleted/${TODAY}"
  cp -a "${TMP_DB}" "${BACKUP_DEST}/db/kantordrive-${TODAY}.db"
  cp -a "${TMP_DB}" "${BACKUP_DEST}/db/latest.db"
  rsync -a --delete --backup --backup-dir="${BACKUP_DEST}/deleted/${TODAY}" "${DATA_DIR}/" "${BACKUP_DEST}/files/"
  find "${BACKUP_DEST}/deleted" -mindepth 1 -maxdepth 1 -type d -mtime +"${RETENTION_DAYS}" -exec rm -rf {} +
  find "${BACKUP_DEST}/db" -name 'kantordrive-*.db' -type f -mtime +"${RETENTION_DAYS}" -delete
fi

write_status "ok" "Backup harian selesai (${RETENTION_DAYS} hari retensi file terhapus)"
echo "Backup selesai ke ${BACKUP_DEST} pada ${NOW_ISO}."

# Kirim backup otomatis ke Bot Telegram jika /etc/kantordrive/telegram.env sudah diisi
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
if [[ -f "${TELEGRAM_ENV_FILE:-/etc/kantordrive/telegram.env}" && -x "${SCRIPT_DIR}/backup-telegram.sh" ]]; then
  "${SCRIPT_DIR}/backup-telegram.sh" || echo "Peringatan: gagal mengirim backup ke Telegram." >&2
fi
