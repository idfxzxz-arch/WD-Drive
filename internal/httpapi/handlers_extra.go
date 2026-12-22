package httpapi

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"kantordrive/internal/audit"
	"kantordrive/internal/auth"
	"kantordrive/internal/share"
	"kantordrive/internal/trash"
)

func (s *Server) requireAdmin(checkCSRF bool, next authedHandler) http.HandlerFunc {
	return s.requireAuth(checkCSRF, func(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
		if sess.User.Role != "admin" {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "Akses khusus admin."})
			return
		}
		next(w, r, sess)
	})
}

func (s *Server) handle2FASetup(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	secret, err := auth.GenerateTOTPSecret()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Gagal membuat secret 2FA."})
		return
	}
	if err := auth.SaveTOTPSecret(s.DB, sess.User.ID, secret); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Gagal menyimpan secret 2FA."})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{
		"secret":      secret,
		"otpauth_url": auth.OTPAuthURL("WD Cloud", sess.User.Username, secret),
	})
}

func (s *Server) handle2FAEnable(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	var req struct {
		Code string `json:"code"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1024)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Format permintaan tidak valid."})
		return
	}
	secret, _, err := auth.GetTOTPSecret(s.DB, sess.User.ID)
	if err != nil || secret == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Silakan mulai pengaturan 2FA terlebih dahulu."})
		return
	}
	if !auth.VerifyTOTP(secret, req.Code, time.Now()) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Kode 2FA tidak valid."})
		return
	}
	if err := auth.SetTOTPEnabled(s.DB, sess.User.ID, true); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Gagal mengaktifkan 2FA."})
		return
	}
	_ = audit.Log(s.DB, &sess.User.ID, "2fa_enable", &sess.User.ID, sess.User.Username, auth.ClientIP(r), "")
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handle2FADisable(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	if sess.User.Role == "admin" {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "2FA wajib aktif untuk akun admin."})
		return
	}
	if err := auth.SetTOTPEnabled(s.DB, sess.User.ID, false); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Gagal menonaktifkan 2FA."})
		return
	}
	_ = audit.Log(s.DB, &sess.User.ID, "2fa_disable", &sess.User.ID, sess.User.Username, auth.ClientIP(r), "")
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleListShared(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	items, err := share.ListSharedWithUser(s.DB, sess.User.ID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Gagal memuat folder bersama."})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleListNodeShares(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	nodeID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || nodeID <= 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "ID tidak valid."})
		return
	}
	if _, err := s.getOwnedNode(nodeID, sess.User.ID); err != nil {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "Hanya pemilik folder yang dapat mengatur akses berbagi."})
		return
	}
	items, err := share.ListForNode(s.DB, nodeID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Gagal memuat daftar berbagi."})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleSetNodeShare(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	nodeID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || nodeID <= 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "ID tidak valid."})
		return
	}
	node, err := s.getOwnedNode(nodeID, sess.User.ID)
	if err != nil || !node.IsDir {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "Folder tidak ditemukan atau bukan milik Anda."})
		return
	}
	var req struct {
		Username   string `json:"username"`
		Permission string `json:"permission"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 2048)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Format permintaan tidak valid."})
		return
	}
	var targetUserID int64
	if err := s.DB.QueryRow(`SELECT id FROM users WHERE username = ?`, strings.ToLower(strings.TrimSpace(req.Username))).Scan(&targetUserID); err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "Pengguna tidak ditemukan."})
		return
	}
	if targetUserID == sess.User.ID {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Tidak perlu berbagi dengan diri sendiri."})
		return
	}
	if err := share.SetShare(s.DB, nodeID, targetUserID, req.Permission); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": capitalize(err.Error())})
		return
	}
	_ = audit.Log(s.DB, &sess.User.ID, "share_set", &nodeID, node.Name, auth.ClientIP(r), req.Username+":"+req.Permission)
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleRemoveNodeShare(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	nodeID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	targetUserID, err2 := strconv.ParseInt(r.PathValue("userId"), 10, 64)
	if err != nil || err2 != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "ID tidak valid."})
		return
	}
	if _, err := s.getOwnedNode(nodeID, sess.User.ID); err != nil {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "Bukan pemilik folder."})
		return
	}
	if err := share.RemoveShare(s.DB, nodeID, targetUserID); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Gagal menghapus akses berbagi."})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleAdminOverview(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	var backupStatus any = map[string]string{"status": "belum ada data backup"}
	if b, err := os.ReadFile(s.Cfg.BackupMetaPath); err == nil {
		var parsed any
		if json.Unmarshal(b, &parsed) == nil {
			backupStatus = parsed
		}
	}
	var userCount int
	_ = s.DB.QueryRow(`SELECT COUNT(1) FROM users`).Scan(&userCount)
	writeJSON(w, http.StatusOK, map[string]any{
		"version":    s.Version,
		"disk":       s.Store.DiskUsage(),
		"backup":     backupStatus,
		"user_count": userCount,
	})
}

func (s *Server) handleAdminListUsers(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	users, err := auth.ListUsers(s.DB)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Gagal memuat daftar pengguna."})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"users": users})
}

func (s *Server) handleAdminCreateUser(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	var req struct {
		Username    string `json:"username"`
		DisplayName string `json:"display_name"`
		Password    string `json:"password"`
		Role        string `json:"role"`
		QuotaGB     *int64 `json:"quota_gb"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Format permintaan tidak valid."})
		return
	}
	if req.Role == "" {
		req.Role = "staff"
	}
	quota := s.Cfg.DefaultQuota
	if req.QuotaGB != nil {
		if *req.QuotaGB < 0 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Kuota tidak valid."})
			return
		}
		quota = (*req.QuotaGB) * 1024 * 1024 * 1024
	}
	u, err := auth.CreateUser(s.DB, req.Username, req.DisplayName, req.Password, req.Role, quota)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": capitalize(err.Error())})
		return
	}
	_ = audit.Log(s.DB, &sess.User.ID, "admin_user_create", &u.ID, u.Username, auth.ClientIP(r), req.Role)
	writeJSON(w, http.StatusCreated, u)
}

func (s *Server) handleAdminUpdateUser(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	targetID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || targetID <= 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "ID tidak valid."})
		return
	}
	var req struct {
		IsActive      *bool  `json:"is_active"`
		ResetPassword string `json:"reset_password"`
		QuotaGB       *int64 `json:"quota_gb"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Format permintaan tidak valid."})
		return
	}
	if req.IsActive != nil {
		if targetID == sess.User.ID && !*req.IsActive {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Tidak bisa menonaktifkan akun sendiri."})
			return
		}
		if err := auth.SetUserActive(s.DB, targetID, *req.IsActive); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": capitalize(err.Error())})
			return
		}
	}
	if req.ResetPassword != "" {
		if err := auth.ResetUserPassword(s.DB, targetID, req.ResetPassword); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": capitalize(err.Error())})
			return
		}
	}
	if req.QuotaGB != nil {
		if *req.QuotaGB < 0 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Kuota tidak valid."})
			return
		}
		if err := auth.SetUserQuota(s.DB, targetID, (*req.QuotaGB)*1024*1024*1024); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": capitalize(err.Error())})
			return
		}
	}
	_ = audit.Log(s.DB, &sess.User.ID, "admin_user_update", &targetID, "", auth.ClientIP(r), "")
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleAdminDeleteUser(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	targetID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || targetID <= 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "ID tidak valid."})
		return
	}
	if targetID == sess.User.ID {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Tidak bisa menghapus akun sendiri."})
		return
	}
	username, err := auth.DeleteUser(s.DB, targetID, sess.User.ID)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": capitalize(err.Error())})
		return
	}
	_ = audit.Log(s.DB, &sess.User.ID, "admin_user_delete", &targetID, username, auth.ClientIP(r), "file dipindahkan ke "+sess.User.Username)
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleAdminLogs(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	limit := 100
	if raw := r.URL.Query().Get("limit"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil {
			limit = n
		}
	}
	logs, err := audit.List(s.DB, limit)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Gagal memuat log aktivitas."})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": logs})
}

func safePreviewMIME(filename string) (string, bool) {
	ext := strings.ToLower(filepath.Ext(filename))
	switch ext {
	case ".jpg", ".jpeg":
		return "image/jpeg", true
	case ".png":
		return "image/png", true
	case ".gif":
		return "image/gif", true
	case ".webp":
		return "image/webp", true
	case ".pdf":
		return "application/pdf", true
	case ".mp4":
		return "video/mp4", true
	case ".webm":
		return "video/webm", true
	case ".ogg", ".ogv":
		return "video/ogg", true
	case ".mov":
		return "video/quicktime", true
	default:
		// Never inline HTML, SVG, JS, XML, or unknown types.
		return "application/octet-stream", false
	}
}

func (s *Server) handlePreviewFile(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "ID tidak valid."})
		return
	}
	perm, _, err := s.resolveAccess(sess.User.ID, id)
	if err != nil || perm == "" {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "File tidak ditemukan."})
		return
	}
	var name, storageKey string
	var isDir int
	var updatedAt int64
	if err := s.DB.QueryRow(
		`SELECT name, is_dir, storage_key, updated_at FROM nodes WHERE id = ? AND trashed_at IS NULL`, id,
	).Scan(&name, &isDir, &storageKey, &updatedAt); err != nil || isDir == 1 {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "File tidak ditemukan."})
		return
	}
	fp, err := s.Store.FilePath(storageKey)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Path tidak valid."})
		return
	}
	f, err := os.Open(fp)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "File fisik tidak ditemukan."})
		return
	}
	defer f.Close()

	mimeType, inlineOK := safePreviewMIME(name)
	w.Header().Set("Content-Type", mimeType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if inlineOK {
		w.Header().Set("Content-Disposition", `inline; filename="`+sanitizeHeaderFilename(name)+`"`)
	} else {
		w.Header().Set("Content-Disposition", `attachment; filename="`+sanitizeHeaderFilename(name)+`"`)
	}
	http.ServeContent(w, r, name, time.Unix(updatedAt, 0), f)
}

func (s *Server) handleListTrash(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	var (
		items []trash.Item
		err   error
	)
	if s.Cfg.SharedWorkspace {
		items, err = trash.ListAll(s.DB)
	} else {
		items, err = trash.List(s.DB, sess.User.ID)
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Gagal memuat tempat sampah."})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleRestoreTrash(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	if err := s.Store.EnsureWritable(); err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": capitalize(err.Error())})
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "ID tidak valid."})
		return
	}
	if s.Cfg.SharedWorkspace {
		err = trash.RestoreAny(s.DB, id)
	} else {
		err = trash.Restore(s.DB, id, sess.User.ID)
	}
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": capitalize(err.Error())})
		return
	}
	_ = audit.Log(s.DB, &sess.User.ID, "restore", &id, "", auth.ClientIP(r), "")
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleDeleteTrashPermanent(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	if err := s.Store.EnsureWritable(); err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": capitalize(err.Error())})
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "ID tidak valid."})
		return
	}
	if s.Cfg.SharedWorkspace {
		err = trash.DeletePermanentAny(s.DB, s.Store, id)
	} else {
		err = trash.DeletePermanent(s.DB, s.Store, id, sess.User.ID)
	}
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": capitalize(err.Error())})
		return
	}
	_ = audit.Log(s.DB, &sess.User.ID, "delete_permanent", &id, "", auth.ClientIP(r), "")
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}
