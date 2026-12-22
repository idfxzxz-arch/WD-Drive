package auth

import (
	"database/sql"
	"errors"
	"time"
)

// ListUsers returns all accounts with their current storage usage.
func ListUsers(db *sql.DB) ([]User, error) {
	rows, err := db.Query(
		`SELECT u.id, u.username, u.display_name, u.role, u.is_active, u.quota_bytes, u.totp_enabled, u.created_at, u.updated_at,
		        COALESCE((SELECT SUM(n.size_bytes) FROM nodes n WHERE n.owner_id = u.id AND n.is_dir = 0), 0)
		 FROM users u
		 ORDER BY u.id ASC`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	users := make([]User, 0)
	for rows.Next() {
		var u User
		var active, totp int
		if err := rows.Scan(&u.ID, &u.Username, &u.DisplayName, &u.Role, &active, &u.QuotaBytes, &totp, &u.CreatedAt, &u.UpdatedAt, &u.UsedBytes); err != nil {
			return nil, err
		}
		u.IsActive = active == 1
		u.TOTPEnabled = totp == 1
		users = append(users, u)
	}
	return users, rows.Err()
}

func SetUserActive(db *sql.DB, userID int64, active bool) error {
	v := 0
	if active {
		v = 1
	}
	res, err := db.Exec(`UPDATE users SET is_active = ?, updated_at = ? WHERE id = ?`, v, time.Now().Unix(), userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errors.New("pengguna tidak ditemukan")
	}
	if !active {
		_, _ = db.Exec(`DELETE FROM sessions WHERE user_id = ?`, userID)
	}
	return nil
}

func ResetUserPassword(db *sql.DB, userID int64, newPassword string) error {
	if len(newPassword) < 8 {
		return errors.New("password minimal 8 karakter")
	}
	hash, err := HashPassword(newPassword)
	if err != nil {
		return err
	}
	res, err := db.Exec(`UPDATE users SET password_hash = ?, updated_at = ? WHERE id = ?`, hash, time.Now().Unix(), userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errors.New("pengguna tidak ditemukan")
	}
	// Revoke existing sessions on password reset.
	_, _ = db.Exec(`DELETE FROM sessions WHERE user_id = ?`, userID)
	return nil
}

func SetUserQuota(db *sql.DB, userID int64, quotaBytes int64) error {
	if quotaBytes < 0 {
		return errors.New("kuota tidak boleh negatif")
	}
	res, err := db.Exec(`UPDATE users SET quota_bytes = ?, updated_at = ? WHERE id = ?`, quotaBytes, time.Now().Unix(), userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errors.New("pengguna tidak ditemukan")
	}
	return nil
}
