#!/usr/bin/env bash
set -euo pipefail

# Installer kantordrive untuk STB B860H (Armbian).
# Jalankan sebagai root: sudo ./scripts/install.sh

APP_USER="kantordrive"
APP_DIR="/opt/kantordrive"
CONF_DIR="/etc/kantordrive"
STATE_DIR="/var/lib/kantordrive"
MOUNT_POINT="/mnt/kantordrive"

if [[ "${EUID}" -ne 0 ]]; then
  echo "Harap jalankan script ini sebagai root (sudo)." >&2
  exit 1
fi

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_DIR="$(cd "${SCRIPT_DIR}/.." && pwd)"

# 1. Deteksi arsitektur CPU
UNAME_M="$(uname -m)"
case "${UNAME_M}" in
  aarch64|arm64) ARCH="arm64" ;;
  armv7l|armhf)  ARCH="armv7" ;;
  *)
    echo "Arsitektur ${UNAME_M} belum didukung otomatis oleh script ini." >&2
    exit 1
    ;;
esac
echo "[1/6] Arsitektur terdeteksi: ${UNAME_M} -> linux/${ARCH}"

# 2. Buat user sistem non-root
if ! id "${APP_USER}" >/dev/null 2>&1; then
  useradd --system --no-create-home --shell /usr/sbin/nologin "${APP_USER}"
  echo "[2/6] User sistem '${APP_USER}' dibuat."
else
  echo "[2/6] User sistem '${APP_USER}' sudah ada."
fi

# 3. Siapkan direktori aplikasi, konfigurasi, database, dan mount point
mkdir -p "${APP_DIR}/scripts" "${CONF_DIR}" "${STATE_DIR}/backups" "${MOUNT_POINT}"
chown -R "${APP_USER}:${APP_USER}" "${STATE_DIR}"
chmod 750 "${STATE_DIR}" "${CONF_DIR}"

# 4. Atur mount HDD via UUID di /etc/fstab (opsional/interaktif jika diberikan)
HDD_UUID="${HDD_UUID:-}"
HDD_FSTYPE="${HDD_FSTYPE:-ext4}"
if [[ -z "${HDD_UUID}" ]]; then
  echo "[4/6] Daftar partisi yang tersedia:"
  blkid || true
  read -r -p "Masukkan UUID HDD 500GB untuk di-mount ke ${MOUNT_POINT} (kosongkan untuk lewati): " HDD_UUID || true
fi

if [[ -n "${HDD_UUID}" ]]; then
  FSTAB_LINE="UUID=${HDD_UUID} ${MOUNT_POINT} ${HDD_FSTYPE} defaults,nofail,noatime,x-systemd.device-timeout=10 0 2"
  if ! grep -q "UUID=${HDD_UUID}" /etc/fstab; then
    echo "${FSTAB_LINE}" >> /etc/fstab
    echo "Baris fstab ditambahkan untuk UUID=${HDD_UUID}."
  fi
  mount -a || echo "Peringatan: mount -a gagal, periksa UUID HDD Anda."
  mkdir -p "${MOUNT_POINT}/data" "${MOUNT_POINT}/chunks"
  chown -R "${APP_USER}:${APP_USER}" "${MOUNT_POINT}/data" "${MOUNT_POINT}/chunks"
else
  echo "[4/6] Pengaturan mount HDD dilewati."
fi

# 5. Salin binary, script, dan konfigurasi awal
if [[ -f "${REPO_DIR}/dist/kantordrive-linux-${ARCH}" ]]; then
  install -m 755 "${REPO_DIR}/dist/kantordrive-linux-${ARCH}" "${APP_DIR}/kantordrive"
elif [[ -f "${REPO_DIR}/kantordrive" ]]; then
  install -m 755 "${REPO_DIR}/kantordrive" "${APP_DIR}/kantordrive"
fi
install -m 755 "${REPO_DIR}/scripts/"*.sh "${APP_DIR}/scripts/"

if [[ ! -f "${CONF_DIR}/config.env" ]]; then
  install -m 640 -o root -g "${APP_USER}" "${REPO_DIR}/deploy/config.env.example" "${CONF_DIR}/config.env"
  echo "File konfigurasi dibuat di ${CONF_DIR}/config.env — silakan sesuaikan sebelum menjalankan service."
fi

if [[ ! -f "${CONF_DIR}/github.token" ]]; then
  touch "${CONF_DIR}/github.token"
  chmod 600 "${CONF_DIR}/github.token"
  echo "Isi ${CONF_DIR}/github.token dengan GitHub token read-only untuk auto-update."
fi

# 6. Pasang systemd service dan timer
install -m 644 "${REPO_DIR}/deploy/kantordrive.service" /etc/systemd/system/kantordrive.service
install -m 644 "${REPO_DIR}/deploy/kantordrive-update.service" /etc/systemd/system/kantordrive-update.service
install -m 644 "${REPO_DIR}/deploy/kantordrive-update.timer" /etc/systemd/system/kantordrive-update.timer

systemctl daemon-reload
systemctl enable kantordrive.service kantordrive-update.timer

echo "[6/6] Instalasi selesai!"
echo "Langkah berikutnya:"
echo "  1. Sesuaikan ${CONF_DIR}/config.env dan ${CONF_DIR}/github.token"
echo "  2. Buat akun admin awal: sudo -u ${APP_USER} env \$(grep -v '^#' ${CONF_DIR}/config.env | xargs) ${APP_DIR}/kantordrive admin create --user admin"
echo "  3. Jalankan service: sudo systemctl start kantordrive.service kantordrive-update.timer"
