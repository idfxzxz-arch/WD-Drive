package upload

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"os"
	"path/filepath"
	"sort"
	"time"

	"kantordrive/internal/auth"
	"kantordrive/internal/storage"
)

var (
	ErrUploadNotFound  = errors.New("sesi upload tidak ditemukan")
	ErrQuotaExceeded   = errors.New("kuota penyimpanan tidak mencukupi")
	ErrUploadTooLarge  = errors.New("ukuran file melebihi batas maksimum")
	ErrMissingChunks   = errors.New("beberapa potongan file belum diterima")
	ErrInvalidChunkIdx = errors.New("indeks potongan file tidak valid")
)

const SessionTTL = 48 * time.Hour

type Session struct {
	ID             string `json:"id"`
	UserID         int64  `json:"user_id"`
	ParentID       *int64 `json:"parent_id,omitempty"`
	Filename       string `json:"filename"`
	TotalSize      int64  `json:"total_size"`
	ChunkSize      int64  `json:"chunk_size"`
	TotalChunks    int    `json:"total_chunks"`
	ReceivedChunks []int  `json:"received_chunks"`
	TempDir        string `json:"-"`
	Status         string `json:"status"`
	ExpiresAt      int64  `json:"expires_at"`
}

type Manager struct {
	DB            *sql.DB
	Store         *storage.Store
	ChunkSize     int64
	MaxUploadSize int64
}

func (m *Manager) totalChunks(totalSize, chunkSize int64) int {
	if totalSize == 0 {
		return 1
	}
	n := totalSize / chunkSize
	if totalSize%chunkSize != 0 {
		n++
	}
	return int(n)
}

func newUploadID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

// Init starts a new chunked upload session (default 20 MB chunks).
func (m *Manager) Init(user auth.User, parentID *int64, ownerID int64, filename string, totalSize int64) (*Session, error) {
	if err := m.Store.EnsureWritable(); err != nil {
		return nil, err
	}
	cleanName, err := storage.ValidateName(filename)
	if err != nil {
		return nil, err
	}
	if totalSize < 0 || totalSize > m.MaxUploadSize {
		return nil, ErrUploadTooLarge
	}

	used, err := auth.UserUsedBytes(m.DB, ownerID)
	if err != nil {
		return nil, err
	}
	var ownerQuota int64
	if err := m.DB.QueryRow(`SELECT quota_bytes FROM users WHERE id = ?`, ownerID).Scan(&ownerQuota); err != nil {
		return nil, err
	}
	if ownerQuota > 0 && used+totalSize > ownerQuota {
		return nil, ErrQuotaExceeded
	}

	id, err := newUploadID()
	if err != nil {
		return nil, err
	}
	tempDir := filepath.Join(m.Store.ChunksDir, id)
	if err := os.MkdirAll(tempDir, 0o750); err != nil {
		return nil, fmt.Errorf("create upload temp dir: %w", err)
	}

	now := time.Now().Unix()
	expiresAt := now + int64(SessionTTL.Seconds())
	_, err = m.DB.Exec(
		`INSERT INTO upload_sessions (id, user_id, parent_id, filename, total_size, chunk_size, received_chunks, temp_dir, status, expires_at, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, '[]', ?, 'open', ?, ?)`,
		id, user.ID, parentID, cleanName, totalSize, m.ChunkSize, tempDir, expiresAt, now,
	)
	if err != nil {
		_ = os.RemoveAll(tempDir)
		return nil, err
	}

	return &Session{
		ID:             id,
		UserID:         user.ID,
		ParentID:       parentID,
		Filename:       cleanName,
		TotalSize:      totalSize,
		ChunkSize:      m.ChunkSize,
		TotalChunks:    m.totalChunks(totalSize, m.ChunkSize),
		ReceivedChunks: []int{},
		TempDir:        tempDir,
		Status:         "open",
		ExpiresAt:      expiresAt,
	}, nil
}

// Get fetches an upload session owned by userID.
func (m *Manager) Get(uploadID string, userID int64) (*Session, error) {
	var s Session
	var parentID sql.NullInt64
	var chunksJSON string
	err := m.DB.QueryRow(
		`SELECT id, user_id, parent_id, filename, total_size, chunk_size, received_chunks, temp_dir, status, expires_at
		 FROM upload_sessions WHERE id = ? AND user_id = ?`,
		uploadID, userID,
	).Scan(&s.ID, &s.UserID, &parentID, &s.Filename, &s.TotalSize, &s.ChunkSize, &chunksJSON, &s.TempDir, &s.Status, &s.ExpiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrUploadNotFound
	}
	if err != nil {
		return nil, err
	}
	if parentID.Valid {
		v := parentID.Int64
		s.ParentID = &v
	}
	_ = json.Unmarshal([]byte(chunksJSON), &s.ReceivedChunks)
	if s.ReceivedChunks == nil {
		s.ReceivedChunks = []int{}
	}
	s.TotalChunks = m.totalChunks(s.TotalSize, s.ChunkSize)
	return &s, nil
}

// SaveChunk streams a single chunk to disk without buffering the entire file in RAM.
func (m *Manager) SaveChunk(uploadID string, userID int64, index int, body io.Reader) (*Session, error) {
	if err := m.Store.EnsureWritable(); err != nil {
		return nil, err
	}
	s, err := m.Get(uploadID, userID)
	if err != nil {
		return nil, err
	}
	if s.Status != "open" {
		return nil, errors.New("sesi upload sudah ditutup")
	}
	if index < 0 || index >= s.TotalChunks {
		return nil, ErrInvalidChunkIdx
	}

	chunkPath := filepath.Join(s.TempDir, fmt.Sprintf("chunk.%d", index))
	tmpPath := chunkPath + ".part"
	f, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o640)
	if err != nil {
		return nil, err
	}

	written, copyErr := io.Copy(f, io.LimitReader(body, s.ChunkSize+1))
	closeErr := f.Close()
	if copyErr != nil || closeErr != nil {
		_ = os.Remove(tmpPath)
		if copyErr != nil {
			return nil, copyErr
		}
		return nil, closeErr
	}
	if written > s.ChunkSize {
		_ = os.Remove(tmpPath)
		return nil, errors.New("ukuran potongan melebihi batas chunk")
	}
	if err := os.Rename(tmpPath, chunkPath); err != nil {
		_ = os.Remove(tmpPath)
		return nil, err
	}

	found := false
	for _, c := range s.ReceivedChunks {
		if c == index {
			found = true
			break
		}
	}
	if !found {
		s.ReceivedChunks = append(s.ReceivedChunks, index)
		sort.Ints(s.ReceivedChunks)
		b, _ := json.Marshal(s.ReceivedChunks)
		if _, err := m.DB.Exec(`UPDATE upload_sessions SET received_chunks = ? WHERE id = ?`, string(b), s.ID); err != nil {
			return nil, err
		}
	}
	return s, nil
}

// Complete concatenates all received chunks into final storage via streaming io.Copy and creates the DB node.
func (m *Manager) Complete(uploadID string, userID int64, ownerID int64) (nodeID int64, size int64, filename string, err error) {
	if err := m.Store.EnsureWritable(); err != nil {
		return 0, 0, "", err
	}
	s, err := m.Get(uploadID, userID)
	if err != nil {
		return 0, 0, "", err
	}
	if len(s.ReceivedChunks) != s.TotalChunks {
		return 0, 0, "", ErrMissingChunks
	}

	// Verify chunk indices 0..TotalChunks-1 exist on disk.
	receivedSet := make(map[int]bool, len(s.ReceivedChunks))
	for _, idx := range s.ReceivedChunks {
		receivedSet[idx] = true
	}
	for i := 0; i < s.TotalChunks; i++ {
		if !receivedSet[i] {
			return 0, 0, "", ErrMissingChunks
		}
	}

	storageKey, err := storage.NewStorageKey()
	if err != nil {
		return 0, 0, "", err
	}
	destPath, err := m.Store.FilePath(storageKey)
	if err != nil {
		return 0, 0, "", err
	}
	if err := m.Store.EnsureParentDir(destPath); err != nil {
		return 0, 0, "", err
	}

	tmpDest := destPath + ".assembling"
	out, err := os.OpenFile(tmpDest, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o640)
	if err != nil {
		return 0, 0, "", err
	}

	var totalWritten int64
	buf := make([]byte, 256*1024) // 256 KB streaming buffer (low RAM)
	for i := 0; i < s.TotalChunks; i++ {
		chunkPath := filepath.Join(s.TempDir, fmt.Sprintf("chunk.%d", i))
		in, openErr := os.Open(chunkPath)
		if openErr != nil {
			_ = out.Close()
			_ = os.Remove(tmpDest)
			return 0, 0, "", ErrMissingChunks
		}
		n, copyErr := io.CopyBuffer(out, in, buf)
		_ = in.Close()
		if copyErr != nil {
			_ = out.Close()
			_ = os.Remove(tmpDest)
			return 0, 0, "", copyErr
		}
		totalWritten += n
	}
	if err := out.Sync(); err != nil {
		_ = out.Close()
		_ = os.Remove(tmpDest)
		return 0, 0, "", err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(tmpDest)
		return 0, 0, "", err
	}

	if s.TotalSize > 0 && totalWritten != s.TotalSize {
		_ = os.Remove(tmpDest)
		return 0, 0, "", fmt.Errorf("ukuran total tidak cocok: dapat %d, harapan %d", totalWritten, s.TotalSize)
	}

	if err := os.Rename(tmpDest, destPath); err != nil {
		_ = os.Remove(tmpDest)
		return 0, 0, "", err
	}

	mimeType := mime.TypeByExtension(filepath.Ext(s.Filename))
	if mimeType == "" {
		mimeType = "application/octet-stream"
	}

	now := time.Now().Unix()
	tx, err := m.DB.Begin()
	if err != nil {
		_ = os.Remove(destPath)
		return 0, 0, "", err
	}
	res, err := tx.Exec(
		`INSERT INTO nodes (parent_id, owner_id, name, is_dir, storage_key, size_bytes, mime_type, created_at, updated_at)
		 VALUES (?, ?, ?, 0, ?, ?, ?, ?, ?)`,
		s.ParentID, ownerID, s.Filename, storageKey, totalWritten, mimeType, now, now,
	)
	if err != nil {
		_ = tx.Rollback()
		_ = os.Remove(destPath)
		return 0, 0, "", err
	}
	nodeID, err = res.LastInsertId()
	if err != nil {
		_ = tx.Rollback()
		_ = os.Remove(destPath)
		return 0, 0, "", err
	}
	_, _ = tx.Exec(`DELETE FROM upload_sessions WHERE id = ?`, s.ID)
	if err := tx.Commit(); err != nil {
		_ = os.Remove(destPath)
		return 0, 0, "", err
	}

	_ = os.RemoveAll(s.TempDir)
	return nodeID, totalWritten, s.Filename, nil
}

// Cancel deletes an upload session and its temporary chunks.
func (m *Manager) Cancel(uploadID string, userID int64) error {
	s, err := m.Get(uploadID, userID)
	if err != nil {
		return err
	}
	_, _ = m.DB.Exec(`DELETE FROM upload_sessions WHERE id = ?`, s.ID)
	_ = os.RemoveAll(s.TempDir)
	return nil
}

// CleanupExpired removes abandoned upload sessions older than their expiry time.
func (m *Manager) CleanupExpired() {
	now := time.Now().Unix()
	rows, err := m.DB.Query(`SELECT id, temp_dir FROM upload_sessions WHERE expires_at <= ?`, now)
	if err != nil {
		return
	}
	type item struct {
		id  string
		dir string
	}
	var items []item
	for rows.Next() {
		var it item
		if err := rows.Scan(&it.id, &it.dir); err == nil {
			items = append(items, it)
		}
	}
	_ = rows.Close()
	for _, it := range items {
		_, _ = m.DB.Exec(`DELETE FROM upload_sessions WHERE id = ?`, it.id)
		if it.dir != "" {
			_ = os.RemoveAll(it.dir)
		}
	}
}
