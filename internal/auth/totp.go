package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"database/sql"
	"encoding/base32"
	"encoding/binary"
	"fmt"
	"net/url"
	"strings"
	"time"
)

const (
	totpPeriod = 30
	totpDigits = 6
)

// GenerateTOTPSecret creates a random base32-encoded secret (RFC 6238).
func GenerateTOTPSecret() (string, error) {
	b := make([]byte, 20)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(b), nil
}

// TOTPCode computes the 6-digit TOTP code for the given secret and timestamp.
func TOTPCode(secret string, t time.Time) (string, error) {
	clean := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(secret), " ", ""))
	key, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(clean)
	if err != nil {
		return "", fmt.Errorf("invalid totp secret: %w", err)
	}
	counter := uint64(t.Unix() / totpPeriod)
	var buf [8]byte
	binary.BigEndian.PutUint64(buf[:], counter)
	mac := hmac.New(sha1.New, key)
	mac.Write(buf[:])
	sum := mac.Sum(nil)
	offset := sum[len(sum)-1] & 0x0f
	code := (binary.BigEndian.Uint32(sum[offset:offset+4]) & 0x7fffffff) % 1000000
	return fmt.Sprintf("%06d", code), nil
}

// VerifyTOTP validates a 6-digit code allowing ±1 time step (30s) for clock skew.
func VerifyTOTP(secret, code string, now time.Time) bool {
	code = strings.TrimSpace(code)
	if len(code) != totpDigits || secret == "" {
		return false
	}
	for _, delta := range []int{-1, 0, 1} {
		expected, err := TOTPCode(secret, now.Add(time.Duration(delta*totpPeriod)*time.Second))
		if err == nil && expected == code {
			return true
		}
	}
	return false
}

// OTPAuthURL generates a standard otpauth:// URI for authenticator apps.
func OTPAuthURL(issuer, username, secret string) string {
	label := url.PathEscape(issuer + ":" + username)
	v := url.Values{}
	v.Set("secret", secret)
	v.Set("issuer", issuer)
	v.Set("digits", "6")
	v.Set("period", "30")
	return fmt.Sprintf("otpauth://totp/%s?%s", label, v.Encode())
}

func GetTOTPSecret(db *sql.DB, userID int64) (secret string, enabled bool, err error) {
	var e int
	err = db.QueryRow(`SELECT totp_secret, totp_enabled FROM users WHERE id = ?`, userID).Scan(&secret, &e)
	return secret, e == 1, err
}

func SaveTOTPSecret(db *sql.DB, userID int64, secret string) error {
	_, err := db.Exec(`UPDATE users SET totp_secret = ?, updated_at = ? WHERE id = ?`, secret, time.Now().Unix(), userID)
	return err
}

func SetTOTPEnabled(db *sql.DB, userID int64, enabled bool) error {
	v := 0
	if enabled {
		v = 1
	}
	var err error
	if !enabled {
		_, err = db.Exec(`UPDATE users SET totp_enabled = 0, totp_secret = '', updated_at = ? WHERE id = ?`, time.Now().Unix(), userID)
	} else {
		_, err = db.Exec(`UPDATE users SET totp_enabled = ?, updated_at = ? WHERE id = ?`, v, time.Now().Unix(), userID)
	}
	return err
}
