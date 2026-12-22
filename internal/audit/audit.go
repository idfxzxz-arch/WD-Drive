package audit

import (
	"database/sql"
	"time"
)

// Entry represents a single activity log record.
type Entry struct {
	ID         int64  `json:"id"`
	UserID     *int64 `json:"user_id,omitempty"`
	Username   string `json:"username"`
	Action     string `json:"action"`
	TargetID   *int64 `json:"target_id,omitempty"`
	TargetName string `json:"target_name"`
	IP         string `json:"ip"`
	Detail     string `json:"detail"`
	CreatedAt  int64  `json:"created_at"`
}

// Log records an activity event. Errors are intentionally returned so callers can log them.
func Log(db *sql.DB, userID *int64, action string, targetID *int64, targetName, ip, detail string) error {
	_, err := db.Exec(
		`INSERT INTO activity_logs (user_id, action, target_id, target_name, ip, detail, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?)`,
		userID, action, targetID, targetName, ip, detail, time.Now().Unix(),
	)
	return err
}

// List returns the latest activity log entries.
func List(db *sql.DB, limit int) ([]Entry, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := db.Query(
		`SELECT a.id, a.user_id, COALESCE(u.username, ''), a.action, a.target_id, a.target_name, a.ip, a.detail, a.created_at
		 FROM activity_logs a
		 LEFT JOIN users u ON u.id = a.user_id
		 ORDER BY a.created_at DESC, a.id DESC
		 LIMIT ?`, limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var entries []Entry
	for rows.Next() {
		var e Entry
		var uid, tid sql.NullInt64
		if err := rows.Scan(&e.ID, &uid, &e.Username, &e.Action, &tid, &e.TargetName, &e.IP, &e.Detail, &e.CreatedAt); err != nil {
			return nil, err
		}
		if uid.Valid {
			v := uid.Int64
			e.UserID = &v
		}
		if tid.Valid {
			v := tid.Int64
			e.TargetID = &v
		}
		entries = append(entries, e)
	}
	return entries, rows.Err()
}
