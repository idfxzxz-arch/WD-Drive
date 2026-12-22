# WD Cloud

Aplikasi web penyimpanan file internal kantor (mirip Google Drive versi sederhana) yang ringan, dirancang khusus untuk **STB B860H (Armbian, RAM terbatas, HDD USB 500GB, LAN 100 Mbps)** dan diakses dari dalam maupun luar kantor melalui **Cloudflare Tunnel**.

## Fitur Utama
- **Backend Go + SQLite tanpa CGO** (`modernc.org/sqlite`), frontend HTML/CSS/JS biasa yang ditanam (`go:embed`) ke satu binary.
- **Hemat RAM**: target idle di bawah 50 MB (`GOMEMLIMIT=40MiB`, `GOGC=50`), tanpa Docker.
- **Streaming I/O**: upload dipecah per **20 MB** (*resumable*), download mendukung **HTTP Range**, download folder sebagai **ZIP streaming**.
- **Multi-user**: peran `admin` dan `staf`, tanpa pendaftaran mandiri, kuota per pengguna.
- **Folder pribadi & folder bersama** dengan hak baca (`read`) atau tulis (`write`).
- **Keamanan**: password `bcrypt`, 2FA TOTP (wajib untuk admin, opsional untuk staf), rate limit login per akun & `CF-Connecting-IP`, cookie `Secure`/`HttpOnly`/`SameSite`, CSRF token, anti path traversal, file upload tidak pernah dirender sebagai HTML atau dieksekusi, berjalan sebagai user non-root, menolak tulis jika HDD tidak ter-mount.
- **Preview** gambar, PDF, dan video tanpa transcoding.
- **Tempat sampah** dengan penghapusan otomatis setelah **30 hari**.
- **Auto-update aman** via GitHub Actions + release + checksum + rollback otomatis.
- **Backup & pemulihan** harian (file yang terhapus di sumber tetap disimpan 30 hari di backup).

---

## 1. Instalasi di STB B860H (Armbian)

1. Siapkan HDD 500GB (disarankan `ext4`) dan catat UUID-nya:
   ```bash
   sudo blkid
   ```
2. Salin hasil build/release (atau clone repo) ke STB, lalu jalankan installer:
   ```bash
   chmod +x scripts/*.sh
   sudo ./scripts/install.sh
   ```
   Installer akan:
   - mendeteksi arsitektur (`arm64` atau `armv7`),
   - membuat user sistem non-root `kantordrive`,
   - menyiapkan `/etc/kantordrive`, `/var/lib/kantordrive`, dan `/mnt/kantordrive`,
   - menambahkan mount HDD berdasarkan UUID ke `/etc/fstab` (dengan opsi `nofail`),
   - memasang `kantordrive.service` dan `kantordrive-update.timer`.
3. Edit konfigurasi di `/etc/kantordrive/config.env`:
   ```bash
   sudo nano /etc/kantordrive/config.env
   ```
   Pastikan `KANTORDRIVE_GITHUB_REPO=pemilik/nama-repo-private` sudah sesuai.
4. Simpan token GitHub read-only (hanya di server, izin `0600`):
   ```bash
   sudo nano /etc/kantordrive/github.token
   sudo chmod 600 /etc/kantordrive/github.token
   ```
5. Buat akun admin awal (tidak ada password default di kode):
   ```bash
   sudo -u kantordrive env $(grep -v '^#' /etc/kantordrive/config.env | xargs) \
     /opt/kantordrive/kantordrive admin create --user admin --name "Admin Kantor"
   ```
6. Jalankan service & timer:
   ```bash
   sudo systemctl start kantordrive.service kantordrive-update.timer
   sudo systemctl status kantordrive.service
   ```
7. Cek endpoint kesehatan:
   ```bash
   curl http://127.0.0.1:8080/health
   ```

> Setelah login pertama sebagai admin, **wajib aktifkan 2FA (TOTP)** menggunakan aplikasi autentikator (Google Authenticator / Aegis / Bitwarden).

---

## 2. Setup Cloudflare Tunnel (Tanpa Port Forwarding)

Aplikasi hanya mendengarkan di `127.0.0.1:8080`.

1. Pasang `cloudflared` di STB (sesuai arsitektur ARM64/ARMv7).
2. Login dan buat tunnel:
   ```bash
   cloudflared tunnel login
   cloudflared tunnel create kantordrive
   cloudflared tunnel route dns kantordrive drive.domainkantor.com
   ```
3. Salin contoh konfigurasi:
   ```bash
   sudo cp deploy/cloudflared-config.example.yml /etc/cloudflared/config.yml
   sudo nano /etc/cloudflared/config.yml
   ```
   Ganti `<TUNNEL-UUID>` dengan UUID tunnel yang dibuat.
4. Pasang dan jalankan sebagai systemd service:
   ```bash
   sudo cloudflared service install
   sudo systemctl enable --now cloudflared
   ```

---

## 3. Update Otomatis

- Setiap `push` ke branch `main` memicu GitHub Actions (`.github/workflows/release.yml`):
  1. Menjalankan `go test -race -v ./...`. Jika gagal, **tidak ada release yang dibuat**.
  2. Build statis `linux/arm64` dan `linux/armv7` (`CGO_ENABLED=0`).
  3. Menghasilkan `SHA256SUMS` dan menerbitkan GitHub Release.
- Di STB, `kantordrive-update.timer` menjalankan `scripts/kantordrive-update.sh` setiap **5 menit**:
  1. Cek release terbaru menggunakan token GitHub read-only.
  2. Lewati jika sudah di versi terbaru atau versi ada di `/var/lib/kantordrive/failed_versions.txt`.
  3. Unduh binary + `SHA256SUMS` dan verifikasi checksum.
  4. Backup database SQLite sebelum mengganti binary.
  5. Ganti binary secara atomik, restart service, lalu cek `/health`.
  6. Jika `/health` gagal: **rollback** binary & database dan catat versi ke `failed_versions.txt`.

Untuk melihat log update:
```bash
journalctl -u kantordrive-update.service -n 50 --no-pager
```

---

## 4. Backup Harian

Script `scripts/backup.sh` mem-backup database SQLite dan seluruh file ke disk eksternal atau komputer lain via SSH. File yang terhapus di sumber tetap disimpan selama **30 hari** di folder `deleted/<YYYY-MM-DD>`.

Contoh ke disk eksternal:
```bash
sudo BACKUP_DEST=/mnt/backup/kantordrive /opt/kantordrive/scripts/backup.sh
```

Contoh ke komputer lain via SSH (disarankan memakai SSH key):
```bash
sudo BACKUP_DEST=backup@192.168.1.50:/srv/backup/kantordrive /opt/kantordrive/scripts/backup.sh
```

Tambahkan ke cron harian (misal jam 02:00 setiap hari):
```bash
sudo crontab -e
# Tambahkan:
0 2 * * * BACKUP_DEST=/mnt/backup/kantordrive /opt/kantordrive/scripts/backup.sh >> /var/log/kantordrive-backup.log 2>&1
```
Status backup terakhir otomatis tercatat di `/var/lib/kantordrive/backup_status.json` dan tampil di halaman **Admin**.

---

## 5. Pemulihan (Restore)

```bash
sudo BACKUP_SRC=/mnt/backup/kantordrive /opt/kantordrive/scripts/restore.sh
```
Script akan meminta konfirmasi `YA`, menghentikan service, memulihkan database & file, memperbaiki kepemilikan ke `kantordrive:kantordrive`, menyalakan service kembali, dan memverifikasi `/health`.

---

## 6. Troubleshooting

- **Error `HDD penyimpanan tidak ter-mount; operasi tulis ditolak`**
  Cek status mount: `mountpoint /mnt/kantordrive` dan `lsblk`. Jika HDD belum ter-mount, periksa kabel/adaptor daya USB HDD lalu jalankan `sudo mount -a`.
- **Service tidak mau start**
  Periksa log: `journalctl -u kantordrive.service -n 100 --no-pager`. Pastikan file `/etc/kantordrive/config.env` ada dan permission `/var/lib/kantordrive` milik user `kantordrive`.
- **Login ditolak `429 Too Many Requests`**
  Rate limit aktif setelah 5 kali salah password (berlangsung 15 menit). Pastikan jam server STB sinkron (`timedatectl`).
- **Kode 2FA (TOTP) selalu ditolak**
  Periksa sinkronisasi waktu STB: `timedatectl status`. Aktifkan NTP (`sudo timedatectl set-ntp true`).
- **Update otomatis tidak berjalan**
  Cek timer: `systemctl list-timers kantordrive-update.timer` dan cek `/var/lib/kantordrive/failed_versions.txt` jika sebuah versi sebelumnya pernah gagal.
- **Membangun manual di komputer pengembang**
  ```bash
  go test -v ./...
  CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -o dist/kantordrive-linux-arm64 ./cmd/kantordrive
  CGO_ENABLED=0 GOOS=linux GOARCH=arm GOARM=7 go build -o dist/kantordrive-linux-armv7 ./cmd/kantordrive
  ```
