package share

import (
	"database/sql"
	"errors"
	"time"
)

// Entry represents a share rule on a folder node.
type Entry struct {
	ID         int64  `json:"id"`
	NodeID     int64  `json:"node_id"`
	UserID     int64  `json:"user_id"`
	Username   string `json:"username"`
	Permission string `json:"permission"` // "read" or "write"
	CreatedAt  int64  `json:"created_at"`
}

// SharedFolder represents a folder shared with the current user.
type SharedFolder struct {
	NodeID     int64  `json:"id"`
	Name       string `json:"name"`
	OwnerID    int64  `json:"owner_id"`
	OwnerName  string `json:"owner_name"`
	Permission string `json:"permission"`
	UpdatedAt  int64  `json:"updated_at"`
}

// ResolvePermission checks a user's effective permission ("write", "read", or "") on a non-trashed node.
// Returns the effective permission and the node's ownerID.
func ResolvePermission(db *sql.DB, userID int64, nodeID int64) (perm string, ownerID int64, err error) {
	var curID int64 = nodeID
	seen := make(map[int64]bool)
	first := true

	for !seen[curID] {
		seen[curID] = true
		var parent sql.NullInt64
		var curOwner int64
		var trashed sql.NullInt64
		if qerr := db.QueryRow(
			`SELECT parent_id, owner_id, trashed_at FROM nodes WHERE id = ?`, curID,
		).Scan(&parent, &curOwner, &trashed); qerr != nil {
			if first {
				return "", 0, qerr
			}
			break
		}
		if first {
			if trashed.Valid {
				return "", 0, sql.ErrNoRows
			}
			ownerID = curOwner
			if curOwner == userID {
				return "write", ownerID, nil
			}
			first = false
		}
		var sharePerm string
		if qerr := db.QueryRow(
			`SELECT permission FROM shares WHERE node_id = ? AND user_id = ?`, curID, userID,
		).Scan(&sharePerm); qerr == nil {
			if sharePerm == "write" {
				return "write", ownerID, nil
			}
			perm = "read"
		}
		if !parent.Valid {
			break
		}
		curID = parent.Int64
	}
	return perm, ownerID, nil
}

// SetShare grants or updates a user's read/write access on a folder.
func SetShare(db *sql.DB, nodeID, userID int64, perm string) error {
	if perm != "read" && perm != "write" {
		return errors.New("hak akses harus read atau write")
	}
	var isDir int
	if err := db.QueryRow(`SELECT is_dir FROM nodes WHERE id = ? AND trashed_at IS NULL`, nodeID).Scan(&isDir); err != nil {
		return errors.New("folder tidak ditemukan")
	}
	if isDir == 0 {
		return errors.New("hanya folder yang dapat dibagikan")
	}
	_, err := db.Exec(
		`INSERT INTO shares (node_id, user_id, permission, created_at)
		 VALUES (?, ?, ?, ?)
		 ON CONFLICT(node_id, user_id) DO UPDATE SET permission = excluded.permission`,
		nodeID, userID, perm, time.Now().Unix(),
	)
	return err
}

func RemoveShare(db *sql.DB, nodeID, userID int64) error {
	_, err := db.Exec(`DELETE FROM shares WHERE node_id = ? AND user_id = ?`, nodeID, userID)
	return err
}

func ListForNode(db *sql.DB, nodeID int64) ([]Entry, error) {
	rows, err := db.Query(
		`SELECT s.id, s.node_id, s.user_id, u.username, s.permission, s.created_at
		 FROM shares s
		 JOIN users u ON u.id = s.user_id
		 WHERE s.node_id = ?
		 ORDER BY u.username ASC`, nodeID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := make([]Entry, 0)
	for rows.Next() {
		var e Entry
		if err := rows.Scan(&e.ID, &e.NodeID, &e.UserID, &e.Username, &e.Permission, &e.CreatedAt); err != nil {
			return nil, err
		}
		items = append(items, e)
	}
	return items, rows.Err()
}

func ListSharedWithUser(db *sql.DB, userID int64) ([]SharedFolder, error) {
	rows, err := db.Query(
		`SELECT n.id, n.name, n.owner_id, u.display_name, s.permission, n.updated_at
		 FROM shares s
		 JOIN nodes n ON n.id = s.node_id
		 JOIN users u ON u.id = n.owner_id
		 WHERE s.user_id = ? AND n.is_dir = 1 AND n.trashed_at IS NULL
		 ORDER BY n.name COLLATE NOCASE ASC`, userID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := make([]SharedFolder, 0)
	for rows.Next() {
		var sf SharedFolder
		if err := rows.Scan(&sf.NodeID, &sf.Name, &sf.OwnerID, &sf.OwnerName, &sf.Permission, &sf.UpdatedAt); err != nil {
			return nil, err
		}
		items = append(items, sf)
	}
	return items, rows.Err()
}
