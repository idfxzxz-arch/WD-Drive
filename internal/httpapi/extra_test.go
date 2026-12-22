package httpapi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"testing"
	"time"

	"kantordrive/internal/auth"
	"kantordrive/internal/trash"
)

func Test2FAAndAdminManagement(t *testing.T) {
	srv, ts := setupTestServer(t, false)
	cookie, csrf := loginTest(t, ts, "admin", "rahasia123", "198.51.100.1")

	// Setup 2FA
	req, _ := http.NewRequest("POST", ts.URL+"/api/auth/2fa/setup", nil)
	req.AddCookie(cookie)
	req.Header.Set("X-CSRF-Token", csrf)
	r, err := http.DefaultClient.Do(req)
	if err != nil || r.StatusCode != http.StatusOK {
		t.Fatalf("2fa setup failed: %v %d", err, r.StatusCode)
	}
	var setupRes struct {
		Secret string `json:"secret"`
	}
	_ = json.NewDecoder(r.Body).Decode(&setupRes)
	_ = r.Body.Close()

	code, err := auth.TOTPCode(setupRes.Secret, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	enableBody, _ := json.Marshal(map[string]string{"code": code})
	req, _ = http.NewRequest("POST", ts.URL+"/api/auth/2fa/enable", bytes.NewReader(enableBody))
	req.AddCookie(cookie)
	req.Header.Set("X-CSRF-Token", csrf)
	r, err = http.DefaultClient.Do(req)
	if err != nil || r.StatusCode != http.StatusOK {
		t.Fatalf("2fa enable failed: %v %d", err, r.StatusCode)
	}
	_ = r.Body.Close()

	// Next login without TOTP code must return totp_required=true.
	loginBody, _ := json.Marshal(map[string]string{"username": "admin", "password": "rahasia123"})
	r, err = http.Post(ts.URL+"/api/auth/login", "application/json", bytes.NewReader(loginBody))
	if err != nil || r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 totp required, got %v %d", err, r.StatusCode)
	}
	var loginErr struct {
		TOTPRequired bool `json:"totp_required"`
	}
	_ = json.NewDecoder(r.Body).Decode(&loginErr)
	_ = r.Body.Close()
	if !loginErr.TOTPRequired {
		t.Fatalf("expected totp_required=true")
	}

	// Login with valid TOTP succeeds.
	loginBody, _ = json.Marshal(map[string]string{"username": "admin", "password": "rahasia123", "totp_code": code})
	r, err = http.Post(ts.URL+"/api/auth/login", "application/json", bytes.NewReader(loginBody))
	if err != nil || r.StatusCode != http.StatusOK {
		t.Fatalf("login with valid TOTP failed: %v %d", err, r.StatusCode)
	}
	_ = r.Body.Close()

	// Admin creates a staff user and checks overview & logs.
	userBody, _ := json.Marshal(map[string]any{
		"username":     "budi",
		"display_name": "Budi Staf",
		"password":     "passwordbudi",
		"role":         "staff",
		"quota_gb":     5,
	})
	req, _ = http.NewRequest("POST", ts.URL+"/api/admin/users", bytes.NewReader(userBody))
	req.AddCookie(cookie)
	req.Header.Set("X-CSRF-Token", csrf)
	r, err = http.DefaultClient.Do(req)
	if err != nil || r.StatusCode != http.StatusCreated {
		t.Fatalf("create staff failed: %v %d", err, r.StatusCode)
	}
	_ = r.Body.Close()

	req, _ = http.NewRequest("GET", ts.URL+"/api/admin/overview", nil)
	req.AddCookie(cookie)
	r, err = http.DefaultClient.Do(req)
	if err != nil || r.StatusCode != http.StatusOK {
		t.Fatalf("admin overview failed: %v %d", err, r.StatusCode)
	}
	_ = r.Body.Close()

	// Verify staff cannot access admin endpoint.
	staffCookie, staffCSRF := loginTest(t, ts, "budi", "passwordbudi", "198.51.100.2")
	req, _ = http.NewRequest("GET", ts.URL+"/api/admin/users", nil)
	req.AddCookie(staffCookie)
	r, _ = http.DefaultClient.Do(req)
	_ = r.Body.Close()
	if r.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for staff accessing admin, got %d", r.StatusCode)
	}

	// Admin creates a folder and shares it read-only with budi.
	req, _ = http.NewRequest("POST", ts.URL+"/api/folders", bytes.NewBufferString(`{"name":"SOP"}`))
	req.AddCookie(cookie)
	req.Header.Set("X-CSRF-Token", csrf)
	r, _ = http.DefaultClient.Do(req)
	var folder Node
	_ = json.NewDecoder(r.Body).Decode(&folder)
	_ = r.Body.Close()

	shareBody, _ := json.Marshal(map[string]string{"username": "budi", "permission": "read"})
	req, _ = http.NewRequest("POST", fmt.Sprintf("%s/api/folders/%d/shares", ts.URL, folder.ID), bytes.NewReader(shareBody))
	req.AddCookie(cookie)
	req.Header.Set("X-CSRF-Token", csrf)
	r, _ = http.DefaultClient.Do(req)
	_ = r.Body.Close()
	if r.StatusCode != http.StatusOK {
		t.Fatalf("share set failed: %d", r.StatusCode)
	}

	// Budi can list shared folder but cannot create subfolder with read-only access.
	req, _ = http.NewRequest("GET", fmt.Sprintf("%s/api/files?parent_id=%d", ts.URL, folder.ID), nil)
	req.AddCookie(staffCookie)
	r, _ = http.DefaultClient.Do(req)
	_ = r.Body.Close()
	if r.StatusCode != http.StatusOK {
		t.Fatalf("staff read shared folder failed: %d", r.StatusCode)
	}

	req, _ = http.NewRequest("POST", ts.URL+"/api/folders", bytes.NewBufferString(fmt.Sprintf(`{"name":"Coba","parent_id":%d}`, folder.ID)))
	req.AddCookie(staffCookie)
	req.Header.Set("X-CSRF-Token", staffCSRF)
	r, _ = http.DefaultClient.Do(req)
	_ = r.Body.Close()
	if r.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 write on read-only share, got %d", r.StatusCode)
	}

	// Upgrade budi to write permission; now creating subfolder must succeed.
	shareBody, _ = json.Marshal(map[string]string{"username": "budi", "permission": "write"})
	req, _ = http.NewRequest("POST", fmt.Sprintf("%s/api/folders/%d/shares", ts.URL, folder.ID), bytes.NewReader(shareBody))
	req.AddCookie(cookie)
	req.Header.Set("X-CSRF-Token", csrf)
	r, _ = http.DefaultClient.Do(req)
	_ = r.Body.Close()

	req, _ = http.NewRequest("POST", ts.URL+"/api/folders", bytes.NewBufferString(fmt.Sprintf(`{"name":"Boleh","parent_id":%d}`, folder.ID)))
	req.AddCookie(staffCookie)
	req.Header.Set("X-CSRF-Token", staffCSRF)
	r, _ = http.DefaultClient.Do(req)
	_ = r.Body.Close()
	if r.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201 write on write share, got %d", r.StatusCode)
	}

	// Verify 30-day trash auto-purge works.
	oldTime := time.Now().Add(-31 * 24 * time.Hour).Unix()
	_, err = srv.DB.Exec(`UPDATE nodes SET trashed_at = ? WHERE id = ?`, oldTime, folder.ID)
	if err != nil {
		t.Fatal(err)
	}
	purged, err := trash.PurgeExpired(srv.DB, srv.Store, time.Now().Add(-trash.RetentionDuration))
	if err != nil || purged != 1 {
		t.Fatalf("expected 1 purged item, got %d err=%v", purged, err)
	}
}

func TestPreviewSafety(t *testing.T) {
	_, ts := setupTestServer(t, false)
	cookie, csrf := loginTest(t, ts, "admin", "rahasia123", "198.51.100.9")

	uploadSimple := func(name string, data []byte) int64 {
		t.Helper()
		initBody, _ := json.Marshal(map[string]any{"filename": name, "total_size": len(data)})
		req, _ := http.NewRequest("POST", ts.URL+"/api/uploads/init", bytes.NewReader(initBody))
		req.AddCookie(cookie)
		req.Header.Set("X-CSRF-Token", csrf)
		r, _ := http.DefaultClient.Do(req)
		var up struct {
			ID string `json:"id"`
		}
		_ = json.NewDecoder(r.Body).Decode(&up)
		_ = r.Body.Close()

		req, _ = http.NewRequest("PUT", fmt.Sprintf("%s/api/uploads/%s/chunks/0", ts.URL, up.ID), bytes.NewReader(data))
		req.AddCookie(cookie)
		req.Header.Set("X-CSRF-Token", csrf)
		r, _ = http.DefaultClient.Do(req)
		_ = r.Body.Close()

		req, _ = http.NewRequest("POST", fmt.Sprintf("%s/api/uploads/%s/complete", ts.URL, up.ID), nil)
		req.AddCookie(cookie)
		req.Header.Set("X-CSRF-Token", csrf)
		r, _ = http.DefaultClient.Do(req)
		var done struct {
			ID int64 `json:"id"`
		}
		_ = json.NewDecoder(r.Body).Decode(&done)
		_ = r.Body.Close()
		return done.ID
	}

	pdfID := uploadSimple("dokumen.pdf", []byte("%PDF-1.4 sample"))
	htmlID := uploadSimple("bahaya.html", []byte("<script>alert(1)</script>"))

	// PDF must preview inline with application/pdf.
	req, _ := http.NewRequest("GET", fmt.Sprintf("%s/api/files/%d/preview", ts.URL, pdfID), nil)
	req.AddCookie(cookie)
	r, _ := http.DefaultClient.Do(req)
	_, _ = io.ReadAll(r.Body)
	_ = r.Body.Close()
	if r.Header.Get("Content-Type") != "application/pdf" {
		t.Fatalf("expected inline pdf, got %q", r.Header.Get("Content-Type"))
	}

	// HTML must NEVER render inline.
	req, _ = http.NewRequest("GET", fmt.Sprintf("%s/api/files/%d/preview", ts.URL, htmlID), nil)
	req.AddCookie(cookie)
	r, _ = http.DefaultClient.Do(req)
	_, _ = io.ReadAll(r.Body)
	_ = r.Body.Close()
	if r.Header.Get("Content-Type") != "application/octet-stream" {
		t.Fatalf("expected safe octet-stream for html, got %q", r.Header.Get("Content-Type"))
	}
	if r.Header.Get("Content-Disposition") != `attachment; filename="bahaya.html"` {
		t.Fatalf("expected attachment for html, got %q", r.Header.Get("Content-Disposition"))
	}
}

func TestSharedWorkspaceMode(t *testing.T) {
	srv, ts := setupTestServer(t, false)
	srv.Cfg.SharedWorkspace = true

	if _, err := auth.CreateUser(srv.DB, "ayu", "Ayu Finance", "passwordayu", "staff", 0); err != nil {
		t.Fatal(err)
	}
	if _, err := auth.CreateUser(srv.DB, "nayla", "Nayla Finance", "passwordnayla", "staff", 0); err != nil {
		t.Fatal(err)
	}

	ayuCookie, ayuCSRF := loginTest(t, ts, "ayu", "passwordayu", "198.51.100.20")
	naylaCookie, naylaCSRF := loginTest(t, ts, "nayla", "passwordnayla", "198.51.100.21")

	// Ayu creates a folder at root.
	req, _ := http.NewRequest("POST", ts.URL+"/api/folders", bytes.NewBufferString(`{"name":"Kas-Kantor"}`))
	req.AddCookie(ayuCookie)
	req.Header.Set("X-CSRF-Token", ayuCSRF)
	r, err := http.DefaultClient.Do(req)
	if err != nil || r.StatusCode != http.StatusCreated {
		t.Fatalf("ayu create folder failed: %v %d", err, r.StatusCode)
	}
	var folder Node
	_ = json.NewDecoder(r.Body).Decode(&folder)
	_ = r.Body.Close()

	// Nayla immediately sees Ayu's folder in root without manual sharing.
	req, _ = http.NewRequest("GET", ts.URL+"/api/files", nil)
	req.AddCookie(naylaCookie)
	r, _ = http.DefaultClient.Do(req)
	var listRes struct {
		Items []Node `json:"items"`
	}
	_ = json.NewDecoder(r.Body).Decode(&listRes)
	_ = r.Body.Close()
	if len(listRes.Items) != 1 || listRes.Items[0].Name != "Kas-Kantor" {
		t.Fatalf("expected nayla to see Ayu's folder, got %+v", listRes.Items)
	}

	// Nayla can rename Ayu's folder directly in shared workspace mode.
	req, _ = http.NewRequest("PATCH", fmt.Sprintf("%s/api/nodes/%d", ts.URL, folder.ID), bytes.NewBufferString(`{"name":"Kas-2026"}`))
	req.AddCookie(naylaCookie)
	req.Header.Set("X-CSRF-Token", naylaCSRF)
	r, _ = http.DefaultClient.Do(req)
	_ = r.Body.Close()
	if r.StatusCode != http.StatusOK {
		t.Fatalf("expected nayla rename to succeed, got %d", r.StatusCode)
	}
}

func TestAdminDeleteUserTransfersFiles(t *testing.T) {
	srv, ts := setupTestServer(t, false)
	adminCookie, adminCSRF := loginTest(t, ts, "admin", "rahasia123", "198.51.100.30")

	u, err := auth.CreateUser(srv.DB, "bian", "Bian Staf", "passwordbian", "staff", 0)
	if err != nil {
		t.Fatal(err)
	}
	bianCookie, bianCSRF := loginTest(t, ts, "bian", "passwordbian", "198.51.100.31")

	// Bian creates a folder before deletion.
	req, _ := http.NewRequest("POST", ts.URL+"/api/folders", bytes.NewBufferString(`{"name":"Arsip-Bian"}`))
	req.AddCookie(bianCookie)
	req.Header.Set("X-CSRF-Token", bianCSRF)
	r, _ := http.DefaultClient.Do(req)
	var folder Node
	_ = json.NewDecoder(r.Body).Decode(&folder)
	_ = r.Body.Close()

	// Admin cannot delete self.
	req, _ = http.NewRequest("DELETE", ts.URL+"/api/admin/users/1", nil)
	req.AddCookie(adminCookie)
	req.Header.Set("X-CSRF-Token", adminCSRF)
	r, _ = http.DefaultClient.Do(req)
	_ = r.Body.Close()
	if r.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 deleting self, got %d", r.StatusCode)
	}

	// Admin deletes bian.
	req, _ = http.NewRequest("DELETE", fmt.Sprintf("%s/api/admin/users/%d", ts.URL, u.ID), nil)
	req.AddCookie(adminCookie)
	req.Header.Set("X-CSRF-Token", adminCSRF)
	r, _ = http.DefaultClient.Do(req)
	_ = r.Body.Close()
	if r.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 deleting staff user, got %d", r.StatusCode)
	}

	// Folder owned by bian must still exist and now belong to admin (id=1).
	var newOwner int64
	if err := srv.DB.QueryRow(`SELECT owner_id FROM nodes WHERE id = ?`, folder.ID).Scan(&newOwner); err != nil {
		t.Fatalf("expected transferred folder to remain, got err=%v", err)
	}
	if newOwner != 1 {
		t.Fatalf("expected owner_id=1 after transfer, got %d", newOwner)
	}
}
