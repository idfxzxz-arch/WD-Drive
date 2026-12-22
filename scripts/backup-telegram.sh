#!/usr/bin/env bash
set -euo pipefail

# Kirim backup database (dan opsional arsip file jika <= 48 MB) ke Bot Telegram.
# Simpan kredensial di /etc/kantordrive/telegram.env (chmod 600).
# JANGAN commit token/chat ID ke Git.

CONF_FILE="${CONF_FILE:-/etc/kantordrive/config.env}"
TG_CONF_FILE="${TG_CONF_FILE:-/etc/kantordrive/telegram.env}"

if [[ -f "${CONF_FILE}" ]]; then
  # shellcheck disable=SC1090
  source "${CONF_FILE}"
fi
if [[ -f "${TG_CONF_FILE}" ]]; then
  # shellcheck disable=SC1090
  source "${TG_CONF_FILE}"
fi

BOT_TOKEN="${TELEGRAM_BOT_TOKEN:-}"
CHAT_ID="${TELEGRAM_CHAT_ID:-}"
SEND_FILES="${TELEGRAM_SEND_FILES:-true}"
MAX_BYTES=$((48 * 1024 * 1024)) # Batas upload Bot API Telegram ~50 MB

if [[ -z "${BOT_TOKEN}" || -z "${CHAT_ID}" ]]; then
  echo "backup-telegram: TELEGRAM_BOT_TOKEN atau TELEGRAM_CHAT_ID belum diisi di ${TG_CONF_FILE}, melewati."
  exit 0
fi

DB_PATH="${KANTORDRIVE_DB_PATH:-/var/lib/kantordrive/kantordrive.db}"
DATA_DIR="${KANTORDRIVE_DATA_DIR:-/mnt/kantordrive/data}"
MOUNT_POINT="${KANTORDRIVE_MOUNT_POINT:-/mnt/kantordrive}"
TODAY="$(date -u +%Y-%m-%d_%H%M)"
TMP_DIR="$(mktemp -d)"
trap 'rm -rf "${TMP_DIR}"' EXIT

if [[ ! -f "${DB_PATH}" ]]; then
  echo "backup-telegram: database tidak ditemukan di ${DB_PATH}" >&2
  exit 1
fi

# 1. Snapshot konsisten database SQLite + kompres gzip
DB_SNAP="${TMP_DIR}/wdcloud-db-${TODAY}.db"
if command -v sqlite3 >/dev/null 2>&1; then
  sqlite3 "${DB_PATH}" ".backup '${DB_SNAP}'"
else
  cp -a "${DB_PATH}" "${DB_SNAP}"
fi
gzip -9 "${DB_SNAP}"
DB_GZ="${DB_SNAP}.gz"

DISK_FREE="$(df -h "${MOUNT_POINT}" 2>/dev/null | awk 'NR==2{print $4 " / " $2}' || echo "-")"
DB_SIZE="$(du -h "${DB_GZ}" | cut -f1)"
CAPTION="📦 Backup WD Cloud (${TODAY} UTC)
🗄 DB: ${DB_SIZE}
💾 Sisa Disk: ${DISK_FREE}"

curl -fsS -o /dev/null \
  -F "chat_id=${CHAT_ID}" \
  -F "document=@${DB_GZ}" \
  -F "caption=${CAPTION}" \
  "https://api.telegram.org/bot${BOT_TOKEN}/sendDocument"
echo "backup-telegram: backup DB terkirim (${DB_SIZE})."

# 2. Opsional: kirim arsip file pengguna jika ukurannya <= 48 MB (batas Telegram Bot API)
if [[ "${SEND_FILES}" == "true" && -d "${DATA_DIR}" ]]; then
  FILES_TAR="${TMP_DIR}/wdcloud-files-${TODAY}.tar.gz"
  tar -czf "${FILES_TAR}" -C "${DATA_DIR}" .
  FILES_BYTES="$(stat -c%s "${FILES_TAR}")"
  if [[ "${FILES_BYTES}" -le "${MAX_BYTES}" ]]; then
    FILES_SIZE="$(du -h "${FILES_TAR}" | cut -f1)"
    curl -fsS -o /dev/null \
      -F "chat_id=${CHAT_ID}" \
      -F "document=@${FILES_TAR}" \
      -F "caption=🗂 Backup file pengguna WD Cloud (${FILES_SIZE})" \
      "https://api.telegram.org/bot${BOT_TOKEN}/sendDocument"
    echo "backup-telegram: backup file terkirim (${FILES_SIZE})."
  else
    FILES_SIZE="$(du -h "${FILES_TAR}" | cut -f1)"
    curl -fsS -o /dev/null \
      -d "chat_id=${CHAT_ID}" \
      --data-urlencode "text=ℹ️ Arsip file pengguna WD Cloud (${FILES_SIZE}) melebihi batas upload Bot Telegram (50 MB). Backup file tetap tersimpan aman di BACKUP_DEST lokal/SSH." \
      "https://api.telegram.org/bot${BOT_TOKEN}/sendMessage"
    echo "backup-telegram: arsip file (${FILES_SIZE}) > 48 MB, hanya notifikasi dikirim."
  fi
fi
