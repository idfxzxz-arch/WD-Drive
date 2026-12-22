package config

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const DefaultChunkSize int64 = 20 * 1024 * 1024 // 20 MB

// Config holds runtime settings loaded from environment variables.
type Config struct {
	ListenAddr     string
	DBPath         string
	DataDir        string
	ChunksDir      string
	MountPoint     string
	RequireMount   bool
	CookieSecure   bool
	SessionTTL     time.Duration
	ChunkSize      int64
	MaxUploadSize  int64
	DefaultQuota    int64
	SharedWorkspace bool
	BackupMetaPath  string
}

// Load reads configuration from environment variables with safe defaults for STB deployment.
func Load() Config {
	dataDir := getEnv("KANTORDRIVE_DATA_DIR", "/mnt/kantordrive/data")
	mountPoint := getEnv("KANTORDRIVE_MOUNT_POINT", filepath.Dir(dataDir))
	return Config{
		ListenAddr:     getEnv("KANTORDRIVE_LISTEN", "127.0.0.1:8080"),
		DBPath:         getEnv("KANTORDRIVE_DB_PATH", "/var/lib/kantordrive/kantordrive.db"),
		DataDir:        dataDir,
		ChunksDir:      getEnv("KANTORDRIVE_CHUNKS_DIR", "/mnt/kantordrive/chunks"),
		MountPoint:     mountPoint,
		RequireMount:   getEnvBool("KANTORDRIVE_REQUIRE_MOUNT", true),
		CookieSecure:   getEnvBool("KANTORDRIVE_COOKIE_SECURE", true),
		SessionTTL:     time.Duration(getEnvInt64("KANTORDRIVE_SESSION_HOURS", 24*7)) * time.Hour,
		ChunkSize:      getEnvInt64("KANTORDRIVE_CHUNK_SIZE", DefaultChunkSize),
		MaxUploadSize:  getEnvInt64("KANTORDRIVE_MAX_UPLOAD_SIZE", 10*1024*1024*1024), // 10 GB default cap
		DefaultQuota:    getEnvInt64("KANTORDRIVE_DEFAULT_QUOTA", 0), // 0 = full HDD shared capacity
		SharedWorkspace: getEnvBool("KANTORDRIVE_SHARED_WORKSPACE", false),
		BackupMetaPath:  getEnv("KANTORDRIVE_BACKUP_STATUS", "/var/lib/kantordrive/backup_status.json"),
	}
}

func getEnv(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func getEnvBool(key string, fallback bool) bool {
	v := strings.TrimSpace(strings.ToLower(os.Getenv(key)))
	switch v {
	case "1", "true", "yes", "on":
		return true
	case "0", "false", "no", "off":
		return false
	default:
		return fallback
	}
}

func getEnvInt64(key string, fallback int64) int64 {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return fallback
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n <= 0 {
		return fallback
	}
	return n
}
