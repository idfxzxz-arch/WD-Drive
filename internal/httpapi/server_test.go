package httpapi

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"kantordrive/internal/auth"
	"kantordrive/internal/config"
	"kantordrive/internal/db"
	"kantordrive/internal/storage"
)

func setupTestServer(t *testing.T, requireMount bool) (*Server, *httptest.Server) {
	t.Helper()
	tmp := t.TempDir()
	cfg := config.Config{
		ListenAddr:    "127.0.0.1:0",
		DBPath:        filepath.Join(tmp, "test.db"),
		DataDir:       filepath.Join(tmp, "data"),
		ChunksDir:     filepath.Join(tmp, "chunks"),
		MountPoint:    tmp,
		RequireMount:  requireMount,
		CookieSecure:  false,
		SessionTTL:    24 * time.Hour,
		ChunkSize:     1024, // 1 KB chunk for fast unit test
		MaxUploadSize: 10 * 1024 * 1024,
		DefaultQuota:  10 * 1024 * 1024,
	}
	conn, err := db.Open(cfg.DBPath)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })

	if _, err := auth.CreateUser(conn, "admin", "Admin Kantor", "rahasia123", "admin", cfg.DefaultQuota); err != nil {
		t.Fatalf("create user: %v", err)
	}

	store := storage.New(cfg.DataDir, cfg.ChunksDir, cfg.MountPoint, cfg.RequireMount)
	srv := New(cfg, conn, store, "test-1.0.0")
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return srv, ts
}

func loginTest(t *testing.T, ts *httptest.Server, user, pass, ip string) (*http.Cookie, string) {
	t.Helper()
	body, _ := json.Marshal(map[string]string{"username": user, "password": pass})
	req, _ := http.NewRequest("POST", ts.URL+"/api/auth/login", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if ip != "" {
		req.Header.Set("CF-Connecting-IP", ip)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("login req: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 login, got %d", resp.StatusCode)
	}
	var out struct {
		CSRFToken string `json:"csrf_token"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&out)
	var sessCookie *http.Cookie
	for _, c := range resp.Cookies() {
		if c.Name == auth.SessionCookieName {
			sessCookie = c
		}
	}
	if sessCookie == nil || out.CSRFToken == "" {
		t.Fatalf("missing session cookie or csrf token")
	}
	return sessCookie, out.CSRFToken
}

func TestHealthAndAuthRateLimit(t *testing.T) {
	_, ts := setupTestServer(t, false)

	resp, err := http.Get(ts.URL + "/health")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("health failed: err=%v status=%v", err, resp)
	}
	_ = resp.Body.Close()

	// Trigger rate limit on wrong password via CF-Connecting-IP.
	for i := 0; i < auth.MaxFailedAttempts; i++ {
		body, _ := json.Marshal(map[string]string{"username": "admin", "password": "wrong"})
		req, _ := http.NewRequest("POST", ts.URL+"/api/auth/login", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("CF-Connecting-IP", "203.0.113.10")
		r, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = r.Body.Close()
	}
	// Next attempt should be 429 Too Many Requests.
	body, _ := json.Marshal(map[string]string{"username": "admin", "password": "wrong"})
	req, _ := http.NewRequest("POST", ts.URL+"/api/auth/login", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("CF-Connecting-IP", "203.0.113.10")
	r, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = r.Body.Close()
	if r.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("expected 429 rate limit, got %d", r.StatusCode)
	}
}

func TestCSRFTraversalAndFileWorkflow(t *testing.T) {
	_, ts := setupTestServer(t, false)
	cookie, csrf := loginTest(t, ts, "admin", "rahasia123", "198.51.100.5")

	// Missing CSRF must fail with 403.
	req, _ := http.NewRequest("POST", ts.URL+"/api/folders", bytes.NewBufferString(`{"name":"Dokumen"}`))
	req.AddCookie(cookie)
	r, _ := http.DefaultClient.Do(req)
	_ = r.Body.Close()
	if r.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 missing CSRF, got %d", r.StatusCode)
	}

	// Path traversal folder name must be rejected.
	req, _ = http.NewRequest("POST", ts.URL+"/api/folders", bytes.NewBufferString(`{"name":"../evil"}`))
	req.AddCookie(cookie)
	req.Header.Set("X-CSRF-Token", csrf)
	r, _ = http.DefaultClient.Do(req)
	_ = r.Body.Close()
	if r.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 traversal name, got %d", r.StatusCode)
	}

	// Create folder.
	req, _ = http.NewRequest("POST", ts.URL+"/api/folders", bytes.NewBufferString(`{"name":"Dokumen"}`))
	req.AddCookie(cookie)
	req.Header.Set("X-CSRF-Token", csrf)
	r, err := http.DefaultClient.Do(req)
	if err != nil || r.StatusCode != http.StatusCreated {
		t.Fatalf("create folder failed: %v %d", err, r.StatusCode)
	}
	var folder Node
	_ = json.NewDecoder(r.Body).Decode(&folder)
	_ = r.Body.Close()

	// Chunked upload across 3 chunks (total 2500 bytes, chunk 1024 bytes).
	payload := bytes.Repeat([]byte("A"), 1024)
	payload = append(payload, bytes.Repeat([]byte("B"), 1024)...)
	payload = append(payload, bytes.Repeat([]byte("C"), 452)...)

	initBody, _ := json.Marshal(map[string]any{
		"parent_id":  folder.ID,
		"filename":   "laporan.html", // Ensure download forces attachment + nosniff
		"total_size": len(payload),
	})
	req, _ = http.NewRequest("POST", ts.URL+"/api/uploads/init", bytes.NewReader(initBody))
	req.AddCookie(cookie)
	req.Header.Set("X-CSRF-Token", csrf)
	r, err = http.DefaultClient.Do(req)
	if err != nil || r.StatusCode != http.StatusCreated {
		t.Fatalf("upload init failed: %v %d", err, r.StatusCode)
	}
	var up struct {
		ID          string `json:"id"`
		ChunkSize   int    `json:"chunk_size"`
		TotalChunks int    `json:"total_chunks"`
	}
	_ = json.NewDecoder(r.Body).Decode(&up)
	_ = r.Body.Close()
	if up.TotalChunks != 3 {
		t.Fatalf("expected 3 chunks, got %d", up.TotalChunks)
	}

	// Upload chunks 0, 1, 2.
	for i := 0; i < up.TotalChunks; i++ {
		start := i * up.ChunkSize
		end := start + up.ChunkSize
		if end > len(payload) {
			end = len(payload)
		}
		req, _ = http.NewRequest("PUT", fmt.Sprintf("%s/api/uploads/%s/chunks/%d", ts.URL, up.ID, i), bytes.NewReader(payload[start:end]))
		req.AddCookie(cookie)
		req.Header.Set("X-CSRF-Token", csrf)
		r, err = http.DefaultClient.Do(req)
		if err != nil || r.StatusCode != http.StatusOK {
			t.Fatalf("upload chunk %d failed: %v %d", i, err, r.StatusCode)
		}
		_ = r.Body.Close()
	}

	// Complete upload.
	req, _ = http.NewRequest("POST", fmt.Sprintf("%s/api/uploads/%s/complete", ts.URL, up.ID), nil)
	req.AddCookie(cookie)
	req.Header.Set("X-CSRF-Token", csrf)
	r, err = http.DefaultClient.Do(req)
	if err != nil || r.StatusCode != http.StatusOK {
		t.Fatalf("upload complete failed: %v %d", err, r.StatusCode)
	}
	var done struct {
		ID int64 `json:"id"`
	}
	_ = json.NewDecoder(r.Body).Decode(&done)
	_ = r.Body.Close()

	// Download with HTTP Range header.
	req, _ = http.NewRequest("GET", fmt.Sprintf("%s/api/files/%d/download", ts.URL, done.ID), nil)
	req.AddCookie(cookie)
	req.Header.Set("Range", "bytes=1024-1033")
	r, err = http.DefaultClient.Do(req)
	if err != nil || r.StatusCode != http.StatusPartialContent {
		t.Fatalf("expected 206 partial content, got %v %d", err, r.StatusCode)
	}
	gotRange, _ := io.ReadAll(r.Body)
	_ = r.Body.Close()
	if string(gotRange) != "BBBBBBBBBB" {
		t.Fatalf("unexpected range content: %q", string(gotRange))
	}
	if r.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("missing nosniff header")
	}
	if got := r.Header.Get("Content-Disposition"); got != `attachment; filename="laporan.html"` {
		t.Fatalf("unexpected Content-Disposition: %q", got)
	}

	// Download folder as streaming ZIP.
	req, _ = http.NewRequest("GET", fmt.Sprintf("%s/api/folders/%d/zip", ts.URL, folder.ID), nil)
	req.AddCookie(cookie)
	r, err = http.DefaultClient.Do(req)
	if err != nil || r.StatusCode != http.StatusOK {
		t.Fatalf("zip download failed: %v %d", err, r.StatusCode)
	}
	zipBytes, _ := io.ReadAll(r.Body)
	_ = r.Body.Close()
	zr, err := zip.NewReader(bytes.NewReader(zipBytes), int64(len(zipBytes)))
	if err != nil {
		t.Fatalf("invalid zip: %v", err)
	}
	found := false
	for _, f := range zr.File {
		if f.Name == "Dokumen/laporan.html" {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected Dokumen/laporan.html inside zip")
	}

	// Search by filename.
	req, _ = http.NewRequest("GET", ts.URL+"/api/files/search?q=laporan", nil)
	req.AddCookie(cookie)
	r, _ = http.DefaultClient.Do(req)
	var searchRes struct {
		Items []Node `json:"items"`
	}
	_ = json.NewDecoder(r.Body).Decode(&searchRes)
	_ = r.Body.Close()
	if len(searchRes.Items) != 1 || searchRes.Items[0].Name != "laporan.html" {
		t.Fatalf("unexpected search result: %+v", searchRes.Items)
	}

	// Soft delete node.
	req, _ = http.NewRequest("DELETE", fmt.Sprintf("%s/api/nodes/%d", ts.URL, done.ID), nil)
	req.AddCookie(cookie)
	req.Header.Set("X-CSRF-Token", csrf)
	r, _ = http.DefaultClient.Do(req)
	_ = r.Body.Close()
	if r.StatusCode != http.StatusOK {
		t.Fatalf("delete failed: %d", r.StatusCode)
	}
}

func TestMountGuardBlocksWrites(t *testing.T) {
	_, ts := setupTestServer(t, true)
	cookie, csrf := loginTest(t, ts, "admin", "rahasia123", "198.51.100.8")

	req, _ := http.NewRequest("POST", ts.URL+"/api/folders", bytes.NewBufferString(`{"name":"HarusGagal"}`))
	req.AddCookie(cookie)
	req.Header.Set("X-CSRF-Token", csrf)
	r, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = r.Body.Close()
	if r.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 when HDD not mounted, got %d", r.StatusCode)
	}
}
