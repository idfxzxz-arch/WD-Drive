package httpapi

import (
	"archive/zip"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"kantordrive/internal/audit"
	"kantordrive/internal/auth"
	"kantordrive/internal/config"
	"kantordrive/internal/share"
	"kantordrive/internal/storage"
	"kantordrive/internal/upload"
	"kantordrive/web"
)

type Server struct {
	Cfg     config.Config
	DB      *sql.DB
	Store   *storage.Store
	Uploads *upload.Manager
	Version string
	mux     *http.ServeMux
}

type Node struct {
	ID         int64  `json:"id"`
	ParentID   *int64 `json:"parent_id,omitempty"`
	OwnerID    int64  `json:"owner_id"`
	Name       string `json:"name"`
	IsDir      bool   `json:"is_dir"`
	SizeBytes  int64  `json:"size_bytes"`
	MimeType   string `json:"mime_type"`
	CreatedAt  int64  `json:"created_at"`
	UpdatedAt  int64  `json:"updated_at"`
	Permission string `json:"permission,omitempty"`
}

func New(cfg config.Config, db *sql.DB, store *storage.Store, version string) *Server {
	s := &Server{
		Cfg:   cfg,
		DB:    db,
		Store: store,
		Uploads: &upload.Manager{
			DB:            db,
			Store:         store,
			ChunkSize:     cfg.ChunkSize,
			MaxUploadSize: cfg.MaxUploadSize,
		},
		Version: version,
		mux:     http.NewServeMux(),
	}
	s.routes()
	return s
}

func (s *Server) Handler() http.Handler {
	return s.securityHeaders(s.mux)
}

func (s *Server) securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "SAMEORIGIN")
		w.Header().Set("Referrer-Policy", "same-origin")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data: blob:; media-src 'self' blob:; frame-src 'self' blob:; style-src 'self' 'unsafe-inline'; script-src 'self'; connect-src 'self'")
		next.ServeHTTP(w, r)
	})
}

func (s *Server) routes() {
	s.mux.HandleFunc("GET /health", s.handleHealth)

	s.mux.HandleFunc("POST /api/auth/login", s.handleLogin)
	s.mux.HandleFunc("POST /api/auth/logout", s.requireAuth(true, s.handleLogout))
	s.mux.HandleFunc("GET /api/auth/me", s.requireAuth(false, s.handleMe))
	s.mux.HandleFunc("POST /api/auth/2fa/setup", s.requireAuth(true, s.handle2FASetup))
	s.mux.HandleFunc("POST /api/auth/2fa/enable", s.requireAuth(true, s.handle2FAEnable))
	s.mux.HandleFunc("POST /api/auth/2fa/disable", s.requireAuth(true, s.handle2FADisable))

	s.mux.HandleFunc("GET /api/files", s.requireAuth(false, s.handleListFiles))
	s.mux.HandleFunc("GET /api/files/search", s.requireAuth(false, s.handleSearchFiles))
	s.mux.HandleFunc("GET /api/folders/all", s.requireAuth(false, s.handleListAllFolders))
	s.mux.HandleFunc("GET /api/shared", s.requireAuth(false, s.handleListShared))
	s.mux.HandleFunc("POST /api/folders", s.requireAuth(true, s.handleCreateFolder))
	s.mux.HandleFunc("GET /api/folders/{id}/shares", s.requireAuth(false, s.handleListNodeShares))
	s.mux.HandleFunc("POST /api/folders/{id}/shares", s.requireAuth(true, s.handleSetNodeShare))
	s.mux.HandleFunc("DELETE /api/folders/{id}/shares/{userId}", s.requireAuth(true, s.handleRemoveNodeShare))
	s.mux.HandleFunc("PATCH /api/nodes/{id}", s.requireAuth(true, s.handleUpdateNode))
	s.mux.HandleFunc("DELETE /api/nodes/{id}", s.requireAuth(true, s.handleDeleteNode))

	s.mux.HandleFunc("GET /api/files/{id}/download", s.requireAuth(false, s.handleDownloadFile))
	s.mux.HandleFunc("GET /api/files/{id}/preview", s.requireAuth(false, s.handlePreviewFile))
	s.mux.HandleFunc("GET /api/folders/{id}/zip", s.requireAuth(false, s.handleDownloadFolderZIP))

	s.mux.HandleFunc("GET /api/trash", s.requireAuth(false, s.handleListTrash))
	s.mux.HandleFunc("POST /api/trash/{id}/restore", s.requireAuth(true, s.handleRestoreTrash))
	s.mux.HandleFunc("DELETE /api/trash/{id}", s.requireAuth(true, s.handleDeleteTrashPermanent))

	s.mux.HandleFunc("GET /api/admin/overview", s.requireAdmin(false, s.handleAdminOverview))
	s.mux.HandleFunc("GET /api/admin/users", s.requireAdmin(false, s.handleAdminListUsers))
	s.mux.HandleFunc("POST /api/admin/users", s.requireAdmin(true, s.handleAdminCreateUser))
	s.mux.HandleFunc("PATCH /api/admin/users/{id}", s.requireAdmin(true, s.handleAdminUpdateUser))
	s.mux.HandleFunc("DELETE /api/admin/users/{id}", s.requireAdmin(true, s.handleAdminDeleteUser))
	s.mux.HandleFunc("GET /api/admin/logs", s.requireAdmin(false, s.handleAdminLogs))

	s.mux.HandleFunc("POST /api/uploads/init", s.requireAuth(true, s.handleUploadInit))
	s.mux.HandleFunc("GET /api/uploads/{id}", s.requireAuth(false, s.handleUploadStatus))
	s.mux.HandleFunc("PUT /api/uploads/{id}/chunks/{index}", s.requireAuth(true, s.handleUploadChunk))
	s.mux.HandleFunc("POST /api/uploads/{id}/complete", s.requireAuth(true, s.handleUploadComplete))
	s.mux.HandleFunc("DELETE /api/uploads/{id}", s.requireAuth(true, s.handleUploadCancel))

	sub, err := fs.Sub(web.Assets, ".")
	if err == nil {
		fileServer := http.FileServer(http.FS(sub))
		indexBytes, _ := fs.ReadFile(sub, "index.html")
		s.mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/" || r.URL.Path == "/index.html" {
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				w.Header().Set("Cache-Control", "no-store")
				body := string(indexBytes)
				body = strings.ReplaceAll(body, `href="/style.css"`, `href="/style.css?v=`+s.Version+`"`)
				body = strings.ReplaceAll(body, `src="/app.js"`, `src="/app.js?v=`+s.Version+`"`)
				body = strings.ReplaceAll(body, `/wd-logo.png`, `/wd-logo.png?v=`+s.Version)
				_, _ = io.WriteString(w, body)
				return
			}
			w.Header().Set("Cache-Control", "no-cache, must-revalidate")
			fileServer.ServeHTTP(w, r)
		})
	}
}

type authedHandler func(w http.ResponseWriter, r *http.Request, sess *auth.Session)

func (s *Server) requireAuth(checkCSRF bool, next authedHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		sess, err := auth.GetSession(s.DB, r)
		if err != nil {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "Silakan masuk terlebih dahulu."})
			return
		}
		if checkCSRF && !auth.ValidateCSRF(sess, r) {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "Token CSRF tidak valid."})
			return
		}
		next(w, r, sess)
	}
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	dbOK := s.DB.Ping() == nil
	mounted := !s.Store.RequireMount || s.Store.IsMounted()
	status := "ok"
	code := http.StatusOK
	if !dbOK {
		status = "error"
		code = http.StatusServiceUnavailable
	}
	writeJSON(w, code, map[string]any{
		"status":      status,
		"version":     s.Version,
		"db_ok":       dbOK,
		"hdd_mounted": mounted,
	})
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
		TOTPCode string `json:"totp_code"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Format permintaan tidak valid."})
		return
	}
	ip := auth.ClientIP(r)
	user, totpEnabled, err := auth.Authenticate(s.DB, req.Username, req.Password, ip)
	if err != nil {
		code := http.StatusUnauthorized
		if errors.Is(err, auth.ErrRateLimited) {
			code = http.StatusTooManyRequests
		} else if errors.Is(err, auth.ErrAccountDisabled) {
			code = http.StatusForbidden
		}
		_ = audit.Log(s.DB, nil, "login_failed", nil, req.Username, ip, err.Error())
		writeJSON(w, code, map[string]string{"error": capitalize(err.Error())})
		return
	}
	if totpEnabled {
		if strings.TrimSpace(req.TOTPCode) == "" {
			writeJSON(w, http.StatusUnauthorized, map[string]any{
				"error":         "Masukkan kode 2FA (6 digit) dari aplikasi autentikator.",
				"totp_required": true,
			})
			return
		}
		secret, _, _ := auth.GetTOTPSecret(s.DB, user.ID)
		if !auth.VerifyTOTP(secret, req.TOTPCode, time.Now()) {
			auth.RecordFailure(s.DB, req.Username, ip)
			_ = audit.Log(s.DB, &user.ID, "login_2fa_failed", &user.ID, user.Username, ip, "")
			writeJSON(w, http.StatusUnauthorized, map[string]any{
				"error":         "Kode 2FA tidak valid.",
				"totp_required": true,
			})
			return
		}
	}
	rawToken, csrfToken, expiresAt, err := auth.CreateSession(s.DB, user.ID, ip, r.UserAgent(), s.Cfg.SessionTTL)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Gagal membuat sesi."})
		return
	}
	auth.SetSessionCookie(w, rawToken, expiresAt, s.Cfg.CookieSecure)
	_ = audit.Log(s.DB, &user.ID, "login", &user.ID, user.Username, ip, "")
	writeJSON(w, http.StatusOK, map[string]any{
		"user":                user,
		"csrf_token":          csrfToken,
		"chunk_size":          s.Cfg.ChunkSize,
		"shared_workspace":    s.Cfg.SharedWorkspace,
		"totp_setup_required": user.Role == "admin" && !totpEnabled,
	})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	auth.DeleteSession(s.DB, sess.TokenHash)
	auth.ClearSessionCookie(w, s.Cfg.CookieSecure)
	_ = audit.Log(s.DB, &sess.User.ID, "logout", &sess.User.ID, sess.User.Username, auth.ClientIP(r), "")
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	writeJSON(w, http.StatusOK, map[string]any{
		"user":                sess.User,
		"csrf_token":          sess.CSRFToken,
		"chunk_size":          s.Cfg.ChunkSize,
		"disk":                s.Store.DiskUsage(),
		"version":             s.Version,
		"shared_workspace":    s.Cfg.SharedWorkspace,
		"totp_setup_required": sess.User.Role == "admin" && !sess.User.TOTPEnabled,
	})
}

func (s *Server) resolveAccess(userID, nodeID int64) (string, int64, error) {
	if s.Cfg.SharedWorkspace {
		var ownerID int64
		err := s.DB.QueryRow(`SELECT owner_id FROM nodes WHERE id = ? AND trashed_at IS NULL`, nodeID).Scan(&ownerID)
		if err != nil {
			return "", 0, err
		}
		return "write", ownerID, nil
	}
	return share.ResolvePermission(s.DB, userID, nodeID)
}

func (s *Server) getAccessibleNode(nodeID, userID int64) (*Node, error) {
	if !s.Cfg.SharedWorkspace {
		return s.getOwnedNode(nodeID, userID)
	}
	var n Node
	var parentID sql.NullInt64
	var isDir int
	err := s.DB.QueryRow(
		`SELECT id, parent_id, owner_id, name, is_dir, size_bytes, mime_type, created_at, updated_at
		 FROM nodes WHERE id = ? AND trashed_at IS NULL`,
		nodeID,
	).Scan(&n.ID, &parentID, &n.OwnerID, &n.Name, &isDir, &n.SizeBytes, &n.MimeType, &n.CreatedAt, &n.UpdatedAt)
	if err != nil {
		return nil, err
	}
	if parentID.Valid {
		v := parentID.Int64
		n.ParentID = &v
	}
	n.IsDir = isDir == 1
	n.Permission = "write"
	return &n, nil
}

func (s *Server) getOwnedNode(nodeID, userID int64) (*Node, error) {
	var n Node
	var parentID sql.NullInt64
	var isDir int
	err := s.DB.QueryRow(
		`SELECT id, parent_id, owner_id, name, is_dir, size_bytes, mime_type, created_at, updated_at
		 FROM nodes WHERE id = ? AND owner_id = ? AND trashed_at IS NULL`,
		nodeID, userID,
	).Scan(&n.ID, &parentID, &n.OwnerID, &n.Name, &isDir, &n.SizeBytes, &n.MimeType, &n.CreatedAt, &n.UpdatedAt)
	if err != nil {
		return nil, err
	}
	if parentID.Valid {
		v := parentID.Int64
		n.ParentID = &v
	}
	n.IsDir = isDir == 1
	n.Permission = "write"
	return &n, nil
}

func (s *Server) buildBreadcrumbs(parentID *int64, userID int64) []Node {
	var crumbs []Node
	cur := parentID
	seen := make(map[int64]bool)
	for cur != nil && !seen[*cur] {
		seen[*cur] = true
		n, err := s.getAccessibleNode(*cur, userID)
		if err != nil {
			break
		}
		crumbs = append([]Node{*n}, crumbs...)
		cur = n.ParentID
	}
	return crumbs
}

func (s *Server) handleListFiles(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	var parentID *int64
	perm := "write"
	if raw := strings.TrimSpace(r.URL.Query().Get("parent_id")); raw != "" {
		id, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || id <= 0 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "parent_id tidak valid."})
			return
		}
		p, _, err := s.resolveAccess(sess.User.ID, id)
		if err != nil || p == "" {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "Folder tidak ditemukan atau tidak memiliki akses."})
			return
		}
		perm = p
		parentID = &id
	}

	var rows *sql.Rows
	var err error
	if parentID == nil {
		if s.Cfg.SharedWorkspace {
			rows, err = s.DB.Query(
				`SELECT id, parent_id, owner_id, name, is_dir, size_bytes, mime_type, created_at, updated_at
				 FROM nodes WHERE parent_id IS NULL AND trashed_at IS NULL
				 ORDER BY is_dir DESC, name COLLATE NOCASE ASC`,
			)
		} else {
			rows, err = s.DB.Query(
				`SELECT id, parent_id, owner_id, name, is_dir, size_bytes, mime_type, created_at, updated_at
				 FROM nodes WHERE owner_id = ? AND parent_id IS NULL AND trashed_at IS NULL
				 ORDER BY is_dir DESC, name COLLATE NOCASE ASC`, sess.User.ID,
			)
		}
	} else {
		rows, err = s.DB.Query(
			`SELECT id, parent_id, owner_id, name, is_dir, size_bytes, mime_type, created_at, updated_at
			 FROM nodes WHERE parent_id = ? AND trashed_at IS NULL
			 ORDER BY is_dir DESC, name COLLATE NOCASE ASC`, *parentID,
		)
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Gagal memuat daftar file."})
		return
	}
	defer rows.Close()

	nodes := make([]Node, 0)
	for rows.Next() {
		var n Node
		var pid sql.NullInt64
		var isDir int
		if err := rows.Scan(&n.ID, &pid, &n.OwnerID, &n.Name, &isDir, &n.SizeBytes, &n.MimeType, &n.CreatedAt, &n.UpdatedAt); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Gagal membaca data file."})
			return
		}
		if pid.Valid {
			v := pid.Int64
			n.ParentID = &v
		}
		n.IsDir = isDir == 1
		n.Permission = perm
		nodes = append(nodes, n)
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"parent_id":   parentID,
		"permission":  perm,
		"breadcrumbs": s.buildBreadcrumbs(parentID, sess.User.ID),
		"items":       nodes,
	})
}

func (s *Server) handleSearchFiles(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q == "" {
		writeJSON(w, http.StatusOK, map[string]any{"items": []Node{}})
		return
	}
	like := "%" + q + "%"
	var rows *sql.Rows
	var err error
	if s.Cfg.SharedWorkspace {
		rows, err = s.DB.Query(
			`SELECT id, parent_id, owner_id, name, is_dir, size_bytes, mime_type, created_at, updated_at
			 FROM nodes WHERE trashed_at IS NULL AND name LIKE ? COLLATE NOCASE
			 ORDER BY is_dir DESC, name COLLATE NOCASE ASC LIMIT 200`,
			like,
		)
	} else {
		rows, err = s.DB.Query(
			`SELECT id, parent_id, owner_id, name, is_dir, size_bytes, mime_type, created_at, updated_at
			 FROM nodes WHERE owner_id = ? AND trashed_at IS NULL AND name LIKE ? COLLATE NOCASE
			 ORDER BY is_dir DESC, name COLLATE NOCASE ASC LIMIT 200`,
			sess.User.ID, like,
		)
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Gagal mencari file."})
		return
	}
	defer rows.Close()

	nodes := make([]Node, 0)
	for rows.Next() {
		var n Node
		var pid sql.NullInt64
		var isDir int
		if err := rows.Scan(&n.ID, &pid, &n.OwnerID, &n.Name, &isDir, &n.SizeBytes, &n.MimeType, &n.CreatedAt, &n.UpdatedAt); err != nil {
			continue
		}
		if pid.Valid {
			v := pid.Int64
			n.ParentID = &v
		}
		n.IsDir = isDir == 1
		n.Permission = "write"
		nodes = append(nodes, n)
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": nodes})
}

func (s *Server) handleListAllFolders(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	type folderOption struct {
		ID       int64  `json:"id"`
		ParentID *int64 `json:"parent_id,omitempty"`
		Name     string `json:"name"`
		Path     string `json:"path"`
	}
	var rows *sql.Rows
	var err error
	if s.Cfg.SharedWorkspace {
		rows, err = s.DB.Query(
			`SELECT id, parent_id, name FROM nodes
			 WHERE is_dir = 1 AND trashed_at IS NULL
			 ORDER BY name COLLATE NOCASE ASC`,
		)
	} else {
		rows, err = s.DB.Query(
			`SELECT id, parent_id, name FROM nodes
			 WHERE owner_id = ? AND is_dir = 1 AND trashed_at IS NULL
			 ORDER BY name COLLATE NOCASE ASC`,
			sess.User.ID,
		)
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Gagal memuat daftar folder."})
		return
	}
	defer rows.Close()

	byID := make(map[int64]folderOption)
	order := make([]int64, 0)
	for rows.Next() {
		var f folderOption
		var pid sql.NullInt64
		if err := rows.Scan(&f.ID, &pid, &f.Name); err != nil {
			continue
		}
		if pid.Valid {
			v := pid.Int64
			f.ParentID = &v
		}
		byID[f.ID] = f
		order = append(order, f.ID)
	}

	buildPath := func(id int64) string {
		parts := []string{}
		cur := id
		seen := make(map[int64]bool)
		for !seen[cur] {
			seen[cur] = true
			f, ok := byID[cur]
			if !ok {
				break
			}
			parts = append([]string{f.Name}, parts...)
			if f.ParentID == nil {
				break
			}
			cur = *f.ParentID
		}
		return strings.Join(parts, " / ")
	}

	out := make([]folderOption, 0, len(order))
	for _, id := range order {
		f := byID[id]
		f.Path = buildPath(id)
		out = append(out, f)
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

func (s *Server) handleCreateFolder(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	if err := s.Store.EnsureWritable(); err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": capitalize(err.Error())})
		return
	}
	var req struct {
		Name     string `json:"name"`
		ParentID *int64 `json:"parent_id"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Format permintaan tidak valid."})
		return
	}
	name, err := storage.ValidateName(req.Name)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": capitalize(err.Error())})
		return
	}
	ownerID := sess.User.ID
	if req.ParentID != nil {
		perm, ow, err := s.resolveAccess(sess.User.ID, *req.ParentID)
		if err != nil || perm != "write" {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "Tidak memiliki izin tulis di folder tujuan."})
			return
		}
		ownerID = ow
	}
	now := time.Now().Unix()
	res, err := s.DB.Exec(
		`INSERT INTO nodes (parent_id, owner_id, name, is_dir, storage_key, size_bytes, mime_type, created_at, updated_at)
		 VALUES (?, ?, ?, 1, '', 0, 'inode/directory', ?, ?)`,
		req.ParentID, ownerID, name, now, now,
	)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Gagal membuat folder."})
		return
	}
	id, _ := res.LastInsertId()
	_ = audit.Log(s.DB, &sess.User.ID, "folder_create", &id, name, auth.ClientIP(r), "")
	writeJSON(w, http.StatusCreated, Node{
		ID:         id,
		ParentID:   req.ParentID,
		OwnerID:    sess.User.ID,
		Name:       name,
		IsDir:      true,
		MimeType:   "inode/directory",
		CreatedAt:  now,
		UpdatedAt:  now,
		Permission: "write",
	})
}

func (s *Server) handleUpdateNode(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	if err := s.Store.EnsureWritable(); err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": capitalize(err.Error())})
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "ID tidak valid."})
		return
	}
	node, err := s.getAccessibleNode(id, sess.User.ID)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "Item tidak ditemukan."})
		return
	}
	var req struct {
		Name        *string `json:"name"`
		Move        bool    `json:"move"`
		NewParentID *int64  `json:"new_parent_id"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Format permintaan tidak valid."})
		return
	}

	newName := node.Name
	if req.Name != nil {
		v, err := storage.ValidateName(*req.Name)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": capitalize(err.Error())})
			return
		}
		newName = v
	}

	newParent := node.ParentID
	if req.Move {
		if req.NewParentID != nil {
			if *req.NewParentID == node.ID {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Tidak bisa memindahkan folder ke dalam dirinya sendiri."})
				return
			}
			target, err := s.getAccessibleNode(*req.NewParentID, sess.User.ID)
			if err != nil || !target.IsDir {
				writeJSON(w, http.StatusNotFound, map[string]string{"error": "Folder tujuan tidak ditemukan."})
				return
			}
			if node.IsDir && s.isDescendant(node.ID, *req.NewParentID) {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Tidak bisa memindahkan folder ke subfolder miliknya."})
				return
			}
		}
		newParent = req.NewParentID
	}

	now := time.Now().Unix()
	if _, err := s.DB.Exec(
		`UPDATE nodes SET name = ?, parent_id = ?, updated_at = ? WHERE id = ?`,
		newName, newParent, now, node.ID,
	); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Gagal memperbarui item."})
		return
	}
	action := "rename"
	if req.Move {
		action = "move"
	}
	_ = audit.Log(s.DB, &sess.User.ID, action, &node.ID, newName, auth.ClientIP(r), node.Name)
	node.Name = newName
	node.ParentID = newParent
	node.UpdatedAt = now
	writeJSON(w, http.StatusOK, node)
}

func (s *Server) isDescendant(ancestorID, candidateID int64) bool {
	cur := candidateID
	seen := make(map[int64]bool)
	for !seen[cur] {
		seen[cur] = true
		var parent sql.NullInt64
		if err := s.DB.QueryRow(`SELECT parent_id FROM nodes WHERE id = ?`, cur).Scan(&parent); err != nil || !parent.Valid {
			return false
		}
		if parent.Int64 == ancestorID {
			return true
		}
		cur = parent.Int64
	}
	return false
}

func (s *Server) handleDeleteNode(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	if err := s.Store.EnsureWritable(); err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": capitalize(err.Error())})
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "ID tidak valid."})
		return
	}
	node, err := s.getAccessibleNode(id, sess.User.ID)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "Item tidak ditemukan."})
		return
	}
	now := time.Now().Unix()
	if _, err := s.DB.Exec(
		`UPDATE nodes SET trashed_at = ?, original_parent_id = parent_id, parent_id = NULL, updated_at = ? WHERE id = ?`,
		now, now, node.ID,
	); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Gagal menghapus item."})
		return
	}
	_ = audit.Log(s.DB, &sess.User.ID, "trash", &node.ID, node.Name, auth.ClientIP(r), "")
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleDownloadFile(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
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
	var name, storageKey, mimeType string
	var isDir int
	var updatedAt int64
	err = s.DB.QueryRow(
		`SELECT name, is_dir, storage_key, mime_type, updated_at
		 FROM nodes WHERE id = ? AND trashed_at IS NULL`,
		id,
	).Scan(&name, &isDir, &storageKey, &mimeType, &updatedAt)
	if err != nil || isDir == 1 {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "File tidak ditemukan."})
		return
	}
	filePath, err := s.Store.FilePath(storageKey)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Path penyimpanan tidak valid."})
		return
	}
	f, err := os.Open(filePath)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "File fisik tidak ditemukan di HDD."})
		return
	}
	defer f.Close()

	// Always download as attachment to prevent HTML/SVG/JS execution in browser.
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, sanitizeHeaderFilename(name)))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, name, time.Unix(updatedAt, 0), f)
}

func (s *Server) handleDownloadFolderZIP(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "ID tidak valid."})
		return
	}
	folder, err := s.getAccessibleNode(id, sess.User.ID)
	if err != nil || !folder.IsDir {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "Folder tidak ditemukan."})
		return
	}

	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s.zip"`, sanitizeHeaderFilename(folder.Name)))
	w.Header().Set("X-Content-Type-Options", "nosniff")

	zw := zip.NewWriter(w)
	defer zw.Close()

	buf := make([]byte, 128*1024) // 128 KB streaming buffer
	var walk func(parentID int64, prefix string) error
	walk = func(parentID int64, prefix string) error {
		var rows *sql.Rows
		var err error
		if s.Cfg.SharedWorkspace {
			rows, err = s.DB.Query(
				`SELECT id, name, is_dir, storage_key FROM nodes
				 WHERE parent_id = ? AND trashed_at IS NULL`,
				parentID,
			)
		} else {
			rows, err = s.DB.Query(
				`SELECT id, name, is_dir, storage_key FROM nodes
				 WHERE parent_id = ? AND owner_id = ? AND trashed_at IS NULL`,
				parentID, sess.User.ID,
			)
		}
		if err != nil {
			return err
		}
		type item struct {
			id    int64
			name  string
			isDir bool
			key   string
		}
		var items []item
		for rows.Next() {
			var it item
			var d int
			if err := rows.Scan(&it.id, &it.name, &d, &it.key); err == nil {
				it.isDir = d == 1
				items = append(items, it)
			}
		}
		_ = rows.Close()

		for _, it := range items {
			entryName := filepath.ToSlash(filepath.Join(prefix, it.name))
			if it.isDir {
				_, _ = zw.Create(entryName + "/")
				if err := walk(it.id, entryName); err != nil {
					return err
				}
				continue
			}
			fp, err := s.Store.FilePath(it.key)
			if err != nil {
				continue
			}
			f, err := os.Open(fp)
			if err != nil {
				continue
			}
			header := &zip.FileHeader{
				Name:   entryName,
				Method: zip.Store, // Avoid CPU spike on ARM STB when streaming large folders
			}
			ew, err := zw.CreateHeader(header)
			if err == nil {
				_, _ = io.CopyBuffer(ew, f, buf)
			}
			_ = f.Close()
		}
		return nil
	}

	_ = walk(folder.ID, folder.Name)
	_ = audit.Log(s.DB, &sess.User.ID, "download_zip", &folder.ID, folder.Name, auth.ClientIP(r), "")
}

func (s *Server) handleUploadInit(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	var req struct {
		ParentID  *int64 `json:"parent_id"`
		Filename  string `json:"filename"`
		TotalSize int64  `json:"total_size"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Format permintaan tidak valid."})
		return
	}
	ownerID := sess.User.ID
	if req.ParentID != nil {
		perm, ow, err := s.resolveAccess(sess.User.ID, *req.ParentID)
		if err != nil || perm != "write" {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "Tidak memiliki izin tulis di folder tujuan."})
			return
		}
		ownerID = ow
	}
	up, err := s.Uploads.Init(sess.User, req.ParentID, ownerID, req.Filename, req.TotalSize)
	if err != nil {
		code := http.StatusBadRequest
		if errors.Is(err, storage.ErrHDDNotMounted) {
			code = http.StatusServiceUnavailable
		} else if errors.Is(err, upload.ErrQuotaExceeded) {
			code = http.StatusRequestEntityTooLarge
		}
		writeJSON(w, code, map[string]string{"error": capitalize(err.Error())})
		return
	}
	writeJSON(w, http.StatusCreated, up)
}

func (s *Server) handleUploadStatus(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	up, err := s.Uploads.Get(r.PathValue("id"), sess.User.ID)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "Sesi upload tidak ditemukan."})
		return
	}
	writeJSON(w, http.StatusOK, up)
}

func (s *Server) handleUploadChunk(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	idx, err := strconv.Atoi(r.PathValue("index"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Indeks chunk tidak valid."})
		return
	}
	up, err := s.Uploads.SaveChunk(r.PathValue("id"), sess.User.ID, idx, r.Body)
	if err != nil {
		code := http.StatusBadRequest
		if errors.Is(err, storage.ErrHDDNotMounted) {
			code = http.StatusServiceUnavailable
		} else if errors.Is(err, upload.ErrUploadNotFound) {
			code = http.StatusNotFound
		}
		writeJSON(w, code, map[string]string{"error": capitalize(err.Error())})
		return
	}
	writeJSON(w, http.StatusOK, up)
}

func (s *Server) handleUploadComplete(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	up, err := s.Uploads.Get(r.PathValue("id"), sess.User.ID)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "Sesi upload tidak ditemukan."})
		return
	}
	ownerID := sess.User.ID
	if up.ParentID != nil {
		perm, ow, perr := share.ResolvePermission(s.DB, sess.User.ID, *up.ParentID)
		if perr != nil || perm != "write" {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "Tidak memiliki izin tulis di folder tujuan."})
			return
		}
		ownerID = ow
	}
	nodeID, size, filename, err := s.Uploads.Complete(r.PathValue("id"), sess.User.ID, ownerID)
	if err != nil {
		code := http.StatusBadRequest
		if errors.Is(err, storage.ErrHDDNotMounted) {
			code = http.StatusServiceUnavailable
		} else if errors.Is(err, upload.ErrUploadNotFound) {
			code = http.StatusNotFound
		}
		writeJSON(w, code, map[string]string{"error": capitalize(err.Error())})
		return
	}
	_ = audit.Log(s.DB, &sess.User.ID, "upload", &nodeID, filename, auth.ClientIP(r), fmt.Sprintf("%d bytes", size))
	writeJSON(w, http.StatusOK, map[string]any{
		"id":         nodeID,
		"name":       filename,
		"size_bytes": size,
	})
}

func (s *Server) handleUploadCancel(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	if err := s.Uploads.Cancel(r.PathValue("id"), sess.User.ID); err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "Sesi upload tidak ditemukan."})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func writeJSON(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(data)
}

func sanitizeHeaderFilename(name string) string {
	r := strings.NewReplacer(`"`, "_", "\r", "", "\n", "")
	return r.Replace(name)
}

func capitalize(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}
