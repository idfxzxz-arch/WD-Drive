#!/usr/bin/env bash
set -euo pipefail

# Updater otomatis kantordrive (dijalankan oleh kantordrive-update.timer tiap 5 menit).
# Alur: cek release terbaru -> lewati jika sudah terpasang/pernah gagal ->
#       unduh binary & SHA256SUMS -> verifikasi checksum -> backup DB ->
#       ganti binary atomik -> restart service -> cek /health -> rollback jika gagal.

CONF_FILE="${CONF_FILE:-/etc/kantordrive/config.env}"
if [[ -f "${CONF_FILE}" ]]; then
  # shellcheck disable=SC1090
  source "${CONF_FILE}"
fi

APP_USER="${APP_USER:-kantordrive}"
APP_BIN="${APP_BIN:-/opt/kantordrive/kantordrive}"
DB_PATH="${KANTORDRIVE_DB_PATH:-/var/lib/kantordrive/kantordrive.db}"
STATE_DIR="$(dirname "${DB_PATH}")"
BACKUP_DIR="${STATE_DIR}/backups"
FAILED_FILE="${STATE_DIR}/failed_versions.txt"
GITHUB_REPO="${KANTORDRIVE_GITHUB_REPO:-}"
TOKEN_FILE="${KANTORDRIVE_GITHUB_TOKEN_FILE:-/etc/kantordrive/github.token}"
HEALTH_URL="${HEALTH_URL:-http://${KANTORDRIVE_LISTEN:-127.0.0.1:8080}/health}"
SERVICE_NAME="${SERVICE_NAME:-kantordrive.service}"

mkdir -p "${BACKUP_DIR}"
touch "${FAILED_FILE}"

if [[ -z "${GITHUB_REPO}" || "${GITHUB_REPO}" == "pemilik/kantordrive" ]]; then
  echo "kantordrive-update: KANTORDRIVE_GITHUB_REPO belum dikonfigurasi, melewati."
  exit 0
fi

if [[ ! -s "${TOKEN_FILE}" ]]; then
  echo "kantordrive-update: file token ${TOKEN_FILE} kosong/tidak ada, melewati."
  exit 0
fi
TOKEN="$(tr -d '\r\n' < "${TOKEN_FILE}")"

UNAME_M="$(uname -m)"
case "${UNAME_M}" in
  aarch64|arm64) ASSET_NAME="kantordrive-linux-arm64" ;;
  armv7l|armhf)  ASSET_NAME="kantordrive-linux-armv7" ;;
  *)
    echo "kantordrive-update: arsitektur tidak didukung: ${UNAME_M}" >&2
    exit 1
    ;;
esac

API_URL="https://api.github.com/repos/${GITHUB_REPO}/releases/latest"
RELEASE_JSON="$(curl -fsSL \
  -H "Authorization: Bearer ${TOKEN}" \
  -H "Accept: application/vnd.github+json" \
  "${API_URL}")"

# Parse tag_name dan asset URL menggunakan python3 (standar di Armbian)
read -r LATEST_TAG BIN_URL SUM_URL < <(python3 -c '
import json, sys
data = json.load(sys.stdin)
tag = data.get("tag_name", "")
bin_url = ""
sum_url = ""
for a in data.get("assets", []):
    if a.get("name") == sys.argv[1]:
        bin_url = a.get("url", "")
    elif a.get("name") == "SHA256SUMS":
        sum_url = a.get("url", "")
print(tag, bin_url, sum_url)
' "${ASSET_NAME}" <<< "${RELEASE_JSON}")

if [[ -z "${LATEST_TAG}" || -z "${BIN_URL}" || -z "${SUM_URL}" ]]; then
  echo "kantordrive-update: release terbaru belum lengkap (tag/binary/SHA256SUMS)."
  exit 0
fi

CURRENT_TAG="none"
if [[ -x "${APP_BIN}" ]]; then
  CURRENT_TAG="$("${APP_BIN}" version 2>/dev/null || echo none)"
fi

if [[ "${LATEST_TAG}" == "${CURRENT_TAG}" ]]; then
  echo "kantordrive-update: sudah di versi terbaru (${CURRENT_TAG})."
  exit 0
fi

if grep -Fxq "${LATEST_TAG}" "${FAILED_FILE}"; then
  echo "kantordrive-update: versi ${LATEST_TAG} pernah gagal sebelumnya, dilewati."
  exit 0
fi

TMP_DIR="$(mktemp -d)"
trap 'rm -rf "${TMP_DIR}"' EXIT

echo "kantordrive-update: mengunduh ${LATEST_TAG} (${ASSET_NAME})..."
curl -fsSL -H "Authorization: Bearer ${TOKEN}" -H "Accept: application/octet-stream" "${BIN_URL}" -o "${TMP_DIR}/${ASSET_NAME}"
curl -fsSL -H "Authorization: Bearer ${TOKEN}" -H "Accept: application/octet-stream" "${SUM_URL}" -o "${TMP_DIR}/SHA256SUMS"

(cd "${TMP_DIR}" && grep " ${ASSET_NAME}\$" SHA256SUMS | sha256sum -c -)
chmod 755 "${TMP_DIR}/${ASSET_NAME}"

# Backup database sebelum ganti binary
TS="$(date -u +%Y%m%dT%H%M%SZ)"
DB_BACKUP="${BACKUP_DIR}/pre-update-${LATEST_TAG}-${TS}.db"
if [[ -f "${DB_PATH}" ]]; then
  if command -v sqlite3 >/dev/null 2>&1; then
    sqlite3 "${DB_PATH}" ".backup '${DB_BACKUP}'"
  else
    cp -a "${DB_PATH}" "${DB_BACKUP}"
  fi
  chown "${APP_USER}:${APP_USER}" "${DB_BACKUP}" 2>/dev/null || true
fi

# Simpan binary lama untuk rollback
OLD_BIN="${APP_BIN}.prev"
if [[ -f "${APP_BIN}" ]]; then
  cp -a "${APP_BIN}" "${OLD_BIN}"
fi

# Ganti binary secara atomik
install -m 755 "${TMP_DIR}/${ASSET_NAME}" "${APP_BIN}.new"
mv -f "${APP_BIN}.new" "${APP_BIN}"

echo "kantordrive-update: me-restart ${SERVICE_NAME}..."
systemctl restart "${SERVICE_NAME}"

# Cek /health hingga 30 detik
HEALTH_OK=0
for _ in $(seq 1 15); do
  if curl -fsS --max-time 2 "${HEALTH_URL}" | grep -q '"db_ok":true'; then
    HEALTH_OK=1
    break
  fi
  sleep 2
done

if [[ "${HEALTH_OK}" -eq 1 ]]; then
  # Simpan maksimal 10 backup DB pre-update terbaru agar disk tetap rapi
  ls -1t "${BACKUP_DIR}"/pre-update-*.db 2>/dev/null | tail -n +11 | xargs -r rm -f || true
  echo "kantordrive-update: berhasil update ke ${LATEST_TAG}."
  exit 0
fi

# Rollback jika /health gagal
echo "kantordrive-update: HEALTH CHECK GAGAL untuk ${LATEST_TAG}! Melakukan rollback..." >&2
echo "${LATEST_TAG}" >> "${FAILED_FILE}"
if [[ -f "${OLD_BIN}" ]]; then
  mv -f "${OLD_BIN}" "${APP_BIN}"
fi
if [[ -f "${DB_BACKUP}" ]]; then
  cp -a "${DB_BACKUP}" "${DB_PATH}"
  chown "${APP_USER}:${APP_USER}" "${DB_PATH}" 2>/dev/null || true
fi
systemctl restart "${SERVICE_NAME}" || true
exit 1
