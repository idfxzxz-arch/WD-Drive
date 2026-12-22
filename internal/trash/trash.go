package trash

import (
	"database/sql"
	"errors"
	"time"

	"kantordrive/internal/storage"
)

const RetentionDuration = 30 * 24 * time.Hour

type Item struct {
	ID               int64  `json:"id"`
	Name             string `json:"name"`
	IsDir            bool   `json:"is_dir"`
	SizeBytes        int64  `json:"size_bytes"`
	TrashedAt        int64  `json:"trashed_at"`
	OriginalParentID *int64 `json:"original_parent_id,omitempty"`
}

func List(db *sql.DB, userID int64) ([]Item, error) {
	rows, err := db.Query(
		`SELECT id, name, is_dir, size_bytes, trashed_at, original_parent_id
		 FROM nodes WHERE owner_id = ? AND trashed_at IS NOT NULL
		 ORDER BY trashed_at DESC`, userID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := make([]Item, 0)
	for rows.Next() {
		var it Item
		var isDir int
		var orig sql.NullInt64
		if err := rows.Scan(&it.ID, &it.Name, &isDir, &it.SizeBytes, &it.TrashedAt, &orig); err != nil {
			return nil, err
		}
		it.IsDir = isDir == 1
		if orig.Valid {
			v := orig.Int64
			it.OriginalParentID = &v
		}
		items = append(items, it)
	}
	return items, rows.Err()
}

func ListAll(db *sql.DB) ([]Item, error) {
	rows, err := db.Query(
		`SELECT id, name, is_dir, size_bytes, trashed_at, original_parent_id
		 FROM nodes WHERE trashed_at IS NOT NULL
		 ORDER BY trashed_at DESC`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := make([]Item, 0)
	for rows.Next() {
		var it Item
		var isDir int
		var orig sql.NullInt64
		if err := rows.Scan(&it.ID, &it.Name, &isDir, &it.SizeBytes, &it.TrashedAt, &orig); err != nil {
			return nil, err
		}
		it.IsDir = isDir == 1
		if orig.Valid {
			v := orig.Int64
			it.OriginalParentID = &v
		}
		items = append(items, it)
	}
	return items, rows.Err()
}

func RestoreAny(db *sql.DB, nodeID int64) error {
	var orig sql.NullInt64
	if err := db.QueryRow(
		`SELECT original_parent_id FROM nodes WHERE id = ? AND trashed_at IS NOT NULL`,
		nodeID,
	).Scan(&orig); err != nil {
		return errors.New("item tidak ditemukan di tempat sampah")
	}

	var targetParent any = nil
	if orig.Valid {
		var exists int
		if err := db.QueryRow(
			`SELECT COUNT(1) FROM nodes WHERE id = ? AND is_dir = 1 AND trashed_at IS NULL`,
			orig.Int64,
		).Scan(&exists); err == nil && exists > 0 {
			targetParent = orig.Int64
		}
	}
	_, err := db.Exec(
		`UPDATE nodes SET trashed_at = NULL, parent_id = ?, original_parent_id = NULL, updated_at = ? WHERE id = ?`,
		targetParent, time.Now().Unix(), nodeID,
	)
	return err
}

func DeletePermanentAny(db *sql.DB, store *storage.Store, nodeID int64) error {
	var count int
	if err := db.QueryRow(
		`SELECT COUNT(1) FROM nodes WHERE id = ? AND trashed_at IS NOT NULL`,
		nodeID,
	).Scan(&count); err != nil || count == 0 {
		return errors.New("item tidak ditemukan di tempat sampah")
	}
	keys, _ := collectKeys(db, nodeID)
	if _, err := db.Exec(`DELETE FROM nodes WHERE id = ?`, nodeID); err != nil {
		return err
	}
	for _, k := range keys {
		_ = store.RemoveFile(k)
	}
	return nil
}

func Restore(db *sql.DB, nodeID, userID int64) error {
	var orig sql.NullInt64
	if err := db.QueryRow(
		`SELECT original_parent_id FROM nodes WHERE id = ? AND owner_id = ? AND trashed_at IS NOT NULL`,
		nodeID, userID,
	).Scan(&orig); err != nil {
		return errors.New("item tidak ditemukan di tempat sampah")
	}

	var targetParent any = nil
	if orig.Valid {
		var exists int
		if err := db.QueryRow(
			`SELECT COUNT(1) FROM nodes WHERE id = ? AND owner_id = ? AND is_dir = 1 AND trashed_at IS NULL`,
			orig.Int64, userID,
		).Scan(&exists); err == nil && exists > 0 {
			targetParent = orig.Int64
		}
	}
	_, err := db.Exec(
		`UPDATE nodes SET trashed_at = NULL, parent_id = ?, original_parent_id = NULL, updated_at = ? WHERE id = ?`,
		targetParent, time.Now().Unix(), nodeID,
	)
	return err
}

func collectKeys(db *sql.DB, rootID int64) ([]string, error) {
	var keys []string
	var walk func(id int64) error
	walk = func(id int64) error {
		var isDir int
		var key string
		if err := db.QueryRow(`SELECT is_dir, storage_key FROM nodes WHERE id = ?`, id).Scan(&isDir, &key); err != nil {
			return err
		}
		if isDir == 0 && key != "" {
			keys = append(keys, key)
			return nil
		}
		rows, err := db.Query(`SELECT id FROM nodes WHERE parent_id = ?`, id)
		if err != nil {
			return err
		}
		var children []int64
		for rows.Next() {
			var cid int64
			if err := rows.Scan(&cid); err == nil {
				children = append(children, cid)
			}
		}
		_ = rows.Close()
		for _, cid := range children {
			if err := walk(cid); err != nil {
				return err
			}
		}
		return nil
	}
	err := walk(rootID)
	return keys, err
}

func DeletePermanent(db *sql.DB, store *storage.Store, nodeID, userID int64) error {
	var count int
	if err := db.QueryRow(
		`SELECT COUNT(1) FROM nodes WHERE id = ? AND owner_id = ? AND trashed_at IS NOT NULL`,
		nodeID, userID,
	).Scan(&count); err != nil || count == 0 {
		return errors.New("item tidak ditemukan di tempat sampah")
	}
	keys, _ := collectKeys(db, nodeID)
	if _, err := db.Exec(`DELETE FROM nodes WHERE id = ? AND owner_id = ?`, nodeID, userID); err != nil {
		return err
	}
	for _, k := range keys {
		_ = store.RemoveFile(k)
	}
	return nil
}

// PurgeExpired permanently deletes items that have been in the trash longer than RetentionDuration (30 days).
func PurgeExpired(db *sql.DB, store *storage.Store, cutoff time.Time) (int, error) {
	rows, err := db.Query(`SELECT id, owner_id FROM nodes WHERE trashed_at IS NOT NULL AND trashed_at <= ?`, cutoff.Unix())
	if err != nil {
		return 0, err
	}
	type pair struct {
		id, owner int64
	}
	var expired []pair
	for rows.Next() {
		var p pair
		if err := rows.Scan(&p.id, &p.owner); err == nil {
			expired = append(expired, p)
		}
	}
	_ = rows.Close()

	purged := 0
	for _, p := range expired {
		if err := DeletePermanent(db, store, p.id, p.owner); err == nil {
			purged++
		}
	}
	return purged, nil
}
