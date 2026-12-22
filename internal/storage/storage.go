package storage

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unicode"
)

var (
	ErrHDDNotMounted = errors.New("HDD penyimpanan tidak ter-mount; operasi tulis ditolak")
	ErrInvalidName   = errors.New("nama file atau folder tidak valid")
)

// Store manages opaque file paths and mount checks on the external HDD.
type Store struct {
	DataDir      string
	ChunksDir    string
	MountPoint   string
	RequireMount bool
}

// DiskInfo reports filesystem capacity for the storage mount point.
type DiskInfo struct {
	Mounted    bool   `json:"mounted"`
	MountPoint string `json:"mount_point"`
	TotalBytes uint64 `json:"total_bytes"`
	FreeBytes  uint64 `json:"free_bytes"`
	UsedBytes  uint64 `json:"used_bytes"`
}

func New(dataDir, chunksDir, mountPoint string, requireMount bool) *Store {
	return &Store{
		DataDir:      filepath.Clean(dataDir),
		ChunksDir:    filepath.Clean(chunksDir),
		MountPoint:   filepath.Clean(mountPoint),
		RequireMount: requireMount,
	}
}

// IsMounted checks whether MountPoint is a distinct mount point from its parent directory.
func (s *Store) IsMounted() bool {
	mp := filepath.Clean(s.MountPoint)
	info, err := os.Stat(mp)
	if err != nil || !info.IsDir() {
		return false
	}
	if mp == "/" {
		return true
	}
	parent := filepath.Dir(mp)
	pinfo, err := os.Stat(parent)
	if err != nil {
		return false
	}
	st, ok1 := info.Sys().(*syscall.Stat_t)
	pst, ok2 := pinfo.Sys().(*syscall.Stat_t)
	if !ok1 || !ok2 {
		return false
	}
	return st.Dev != pst.Dev
}

// EnsureWritable returns ErrHDDNotMounted when RequireMount is true and the HDD is not mounted.
func (s *Store) EnsureWritable() error {
	if s.RequireMount && !s.IsMounted() {
		return ErrHDDNotMounted
	}
	if err := os.MkdirAll(s.DataDir, 0o750); err != nil {
		return fmt.Errorf("create data dir: %w", err)
	}
	if err := os.MkdirAll(s.ChunksDir, 0o750); err != nil {
		return fmt.Errorf("create chunks dir: %w", err)
	}
	return nil
}

// DiskUsage returns capacity stats via statfs.
func (s *Store) DiskUsage() DiskInfo {
	mounted := !s.RequireMount || s.IsMounted()
	info := DiskInfo{
		Mounted:    mounted,
		MountPoint: s.MountPoint,
	}
	if !mounted {
		return info
	}
	target := s.MountPoint
	if _, err := os.Stat(target); err != nil {
		target = s.DataDir
	}
	var fs syscall.Statfs_t
	if err := syscall.Statfs(target, &fs); err != nil {
		return info
	}
	bsize := uint64(fs.Bsize)
	info.TotalBytes = fs.Blocks * bsize
	info.FreeBytes = fs.Bavail * bsize
	if info.TotalBytes >= fs.Bfree*bsize {
		info.UsedBytes = info.TotalBytes - fs.Bfree*bsize
	}
	return info
}

// ValidateName rejects unsafe filenames/folder names that could enable traversal or filesystem issues.
func ValidateName(name string) (string, error) {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" || len(trimmed) > 255 {
		return "", ErrInvalidName
	}
	if trimmed == "." || trimmed == ".." {
		return "", ErrInvalidName
	}
	if strings.ContainsAny(trimmed, "/\\\x00") {
		return "", ErrInvalidName
	}
	for _, r := range trimmed {
		if unicode.IsControl(r) {
			return "", ErrInvalidName
		}
	}
	return trimmed, nil
}

// NewStorageKey generates a random hex key used instead of user-supplied filenames on disk.
func NewStorageKey() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

// FilePath resolves a validated opaque storage key to a path inside DataDir.
func (s *Store) FilePath(key string) (string, error) {
	if len(key) < 8 || len(key) > 64 {
		return "", errors.New("invalid storage key")
	}
	for _, c := range key {
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return "", errors.New("invalid storage key characters")
		}
	}
	rel := filepath.Join(key[:2], key)
	full := filepath.Clean(filepath.Join(s.DataDir, rel))
	if !strings.HasPrefix(full, s.DataDir+string(os.PathSeparator)) {
		return "", errors.New("storage path escapes data dir")
	}
	return full, nil
}

// EnsureParentDir creates the shard directory for a storage key path.
func (s *Store) EnsureParentDir(filePath string) error {
	return os.MkdirAll(filepath.Dir(filePath), 0o750)
}

// RemoveFile removes a stored file if it exists, ignoring not-exist errors.
func (s *Store) RemoveFile(key string) error {
	if key == "" {
		return nil
	}
	p, err := s.FilePath(key)
	if err != nil {
		return err
	}
	if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}
