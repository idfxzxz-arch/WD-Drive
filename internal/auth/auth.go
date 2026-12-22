package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net"
	"net/http"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"
)

const (
	SessionCookieName = "kantordrive_session"
	CSRFHeaderName    = "X-CSRF-Token"

	MaxFailedAttempts = 5
	LockDuration      = 15 * time.Minute
	BcryptCost        = 10 // Balanced for low-CPU ARM STB while remaining strong
)

var (
	ErrInvalidCredentials = errors.New("username atau password salah")
	ErrAccountDisabled    = errors.New("akun dinonaktifkan")
	ErrRateLimited        = errors.New("terlalu banyak percobaan login gagal; coba lagi nanti")
	ErrUnauthorized       = errors.New("sesi tidak valid atau sudah berakhir")
)

type User struct {
	ID          int64  `json:"id"`
	Username    string `json:"username"`
	DisplayName string `json:"display_name"`
	Role        string `json:"role"`
	IsActive    bool   `json:"is_active"`
	QuotaBytes  int64  `json:"quota_bytes"`
	UsedBytes   int64  `json:"used_bytes"`
	TOTPEnabled bool   `json:"totp_enabled"`
	CreatedAt   int64  `json:"created_at"`
	UpdatedAt   int64  `json:"updated_at"`
}

type Session struct {
	TokenHash string
	User      User
	CSRFToken string
	IP        string
	ExpiresAt int64
}

func HashPassword(password string) (string, error) {
	b, err := bcrypt.GenerateFromPassword([]byte(password), BcryptCost)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func CheckPassword(hash, password string) bool {
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) == nil
}

func HashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func randomToken(numBytes int) (string, error) {
	b := make([]byte, numBytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// ClientIP returns CF-Connecting-IP when behind Cloudflare Tunnel, otherwise RemoteAddr host.
func ClientIP(r *http.Request) string {
	if ip := strings.TrimSpace(r.Header.Get("CF-Connecting-IP")); ip != "" {
		if parsed := net.ParseIP(ip); parsed != nil {
			return parsed.String()
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err == nil && host != "" {
		return host
	}
	return r.RemoteAddr
}

func IsLocked(db *sql.DB, username, ip string) bool {
	now := time.Now().Unix()
	var lockedUntil int64
	if err := db.QueryRow(
		`SELECT COALESCE(MAX(locked_until), 0) FROM login_attempts
		 WHERE (key = ? AND kind = 'account') OR (key = ? AND kind = 'ip')`,
		strings.ToLower(strings.TrimSpace(username)), ip,
	).Scan(&lockedUntil); err != nil {
		return false
	}
	return lockedUntil > now
}

func RecordFailure(db *sql.DB, username, ip string) {
	now := time.Now().Unix()
	bump := func(key, kind string) {
		if key == "" {
			return
		}
		var attempts int
		var lockedUntil int64
		err := db.QueryRow(`SELECT attempts, locked_until FROM login_attempts WHERE key = ?`, key).Scan(&attempts, &lockedUntil)
		if errors.Is(err, sql.ErrNoRows) {
			attempts = 1
			lockedUntil = 0
		} else if err == nil {
			// Reset counter if previous lock expired long ago.
			if lockedUntil > 0 && lockedUntil <= now {
				attempts = 1
				lockedUntil = 0
			} else {
				attempts++
			}
		} else {
			return
		}
		if attempts >= MaxFailedAttempts {
			lockedUntil = now + int64(LockDuration.Seconds())
		}
		_, _ = db.Exec(
			`INSERT INTO login_attempts (key, kind, attempts, locked_until, updated_at)
			 VALUES (?, ?, ?, ?, ?)
			 ON CONFLICT(key) DO UPDATE SET attempts=excluded.attempts, locked_until=excluded.locked_until, updated_at=excluded.updated_at`,
			key, kind, attempts, lockedUntil, now,
		)
	}
	bump(strings.ToLower(strings.TrimSpace(username)), "account")
	bump(ip, "ip")
}

func ClearFailures(db *sql.DB, username, ip string) {
	_, _ = db.Exec(`DELETE FROM login_attempts WHERE key = ? AND kind = 'account'`, strings.ToLower(strings.TrimSpace(username)))
	_, _ = db.Exec(`DELETE FROM login_attempts WHERE key = ? AND kind = 'ip'`, ip)
}

// CreateUser creates a new user account with a bcrypt-hashed password.
func CreateUser(db *sql.DB, username, displayName, password, role string, quotaBytes int64) (User, error) {
	username = strings.ToLower(strings.TrimSpace(username))
	displayName = strings.TrimSpace(displayName)
	if username == "" {
		return User{}, errors.New("username tidak boleh kosong")
	}
	if displayName == "" {
		displayName = username
	}
	if role != "admin" && role != "staff" {
		return User{}, errors.New("peran harus admin atau staff")
	}
	if len(password) < 8 {
		return User{}, errors.New("password minimal 8 karakter")
	}
	hash, err := HashPassword(password)
	if err != nil {
		return User{}, err
	}
	now := time.Now().Unix()
	res, err := db.Exec(
		`INSERT INTO users (username, display_name, password_hash, role, is_active, quota_bytes, created_at, updated_at)
		 VALUES (?, ?, ?, ?, 1, ?, ?, ?)`,
		username, displayName, hash, role, quotaBytes, now, now,
	)
	if err != nil {
		return User{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return User{}, err
	}
	return User{
		ID:          id,
		Username:    username,
		DisplayName: displayName,
		Role:        role,
		IsActive:    true,
		QuotaBytes:  quotaBytes,
		CreatedAt:   now,
		UpdatedAt:   now,
	}, nil
}

// Authenticate verifies username/password with rate limiting.
func Authenticate(db *sql.DB, username, password, ip string) (User, bool, error) {
	username = strings.ToLower(strings.TrimSpace(username))
	if IsLocked(db, username, ip) {
		return User{}, false, ErrRateLimited
	}

	var u User
	var hash string
	var isActive, totpEnabled int
	var totpSecret string
	err := db.QueryRow(
		`SELECT id, username, display_name, password_hash, role, is_active, quota_bytes, totp_secret, totp_enabled, created_at, updated_at
		 FROM users WHERE username = ?`, username,
	).Scan(&u.ID, &u.Username, &u.DisplayName, &hash, &u.Role, &isActive, &u.QuotaBytes, &totpSecret, &totpEnabled, &u.CreatedAt, &u.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		RecordFailure(db, username, ip)
		return User{}, false, ErrInvalidCredentials
	}
	if err != nil {
		return User{}, false, err
	}
	if !CheckPassword(hash, password) {
		RecordFailure(db, username, ip)
		return User{}, false, ErrInvalidCredentials
	}
	if isActive == 0 {
		return User{}, false, ErrAccountDisabled
	}
	u.IsActive = true
	u.TOTPEnabled = totpEnabled == 1

	ClearFailures(db, username, ip)
	used, _ := UserUsedBytes(db, u.ID)
	u.UsedBytes = used
	return u, totpEnabled == 1, nil
}

// UserUsedBytes sums the size of non-trashed (and trashed) files owned by a user.
func UserUsedBytes(db *sql.DB, userID int64) (int64, error) {
	var used int64
	err := db.QueryRow(
		`SELECT COALESCE(SUM(size_bytes), 0) FROM nodes WHERE owner_id = ? AND is_dir = 0`, userID,
	).Scan(&used)
	return used, err
}

func CreateSession(db *sql.DB, userID int64, ip, userAgent string, ttl time.Duration) (rawToken, csrfToken string, expiresAt int64, err error) {
	rawToken, err = randomToken(32)
	if err != nil {
		return "", "", 0, err
	}
	csrfToken, err = randomToken(24)
	if err != nil {
		return "", "", 0, err
	}
	now := time.Now().Unix()
	expiresAt = now + int64(ttl.Seconds())
	_, err = db.Exec(
		`INSERT INTO sessions (token_hash, user_id, csrf_token, ip, user_agent, expires_at, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?)`,
		HashToken(rawToken), userID, csrfToken, ip, userAgent, expiresAt, now,
	)
	if err != nil {
		return "", "", 0, err
	}
	return rawToken, csrfToken, expiresAt, nil
}

func GetSession(db *sql.DB, r *http.Request) (*Session, error) {
	c, err := r.Cookie(SessionCookieName)
	if err != nil || c.Value == "" {
		return nil, ErrUnauthorized
	}
	tokenHash := HashToken(c.Value)
	now := time.Now().Unix()
	var s Session
	var isActive, totpEnabled int
	err = db.QueryRow(
		`SELECT s.token_hash, s.csrf_token, s.ip, s.expires_at,
		        u.id, u.username, u.display_name, u.role, u.is_active, u.quota_bytes, u.totp_enabled, u.created_at, u.updated_at
		 FROM sessions s
		 JOIN users u ON u.id = s.user_id
		 WHERE s.token_hash = ? AND s.expires_at > ?`,
		tokenHash, now,
	).Scan(
		&s.TokenHash, &s.CSRFToken, &s.IP, &s.ExpiresAt,
		&s.User.ID, &s.User.Username, &s.User.DisplayName, &s.User.Role, &isActive, &s.User.QuotaBytes, &totpEnabled, &s.User.CreatedAt, &s.User.UpdatedAt,
	)
	if err != nil || isActive == 0 {
		return nil, ErrUnauthorized
	}
	s.User.IsActive = true
	s.User.TOTPEnabled = totpEnabled == 1
	used, _ := UserUsedBytes(db, s.User.ID)
	s.User.UsedBytes = used
	return &s, nil
}

func DeleteSession(db *sql.DB, tokenHash string) {
	_, _ = db.Exec(`DELETE FROM sessions WHERE token_hash = ?`, tokenHash)
}

func DeleteExpiredSessions(db *sql.DB) {
	_, _ = db.Exec(`DELETE FROM sessions WHERE expires_at <= ?`, time.Now().Unix())
}

func ValidateCSRF(s *Session, r *http.Request) bool {
	got := r.Header.Get(CSRFHeaderName)
	if got == "" || s.CSRFToken == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(got), []byte(s.CSRFToken)) == 1
}

func SetSessionCookie(w http.ResponseWriter, rawToken string, expiresAt int64, secure bool) {
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookieName,
		Value:    rawToken,
		Path:     "/",
		Expires:  time.Unix(expiresAt, 0),
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
	})
}

func ClearSessionCookie(w http.ResponseWriter, secure bool) {
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
	})
}
