package main

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"kantordrive/internal/auth"
	"kantordrive/internal/config"
	"kantordrive/internal/db"
	"kantordrive/internal/httpapi"
	"kantordrive/internal/storage"
	"kantordrive/internal/trash"
)

// Version is set at build time via -ldflags "-X main.Version=...".
var Version = "dev"

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "version":
			fmt.Println(Version)
			return
		case "admin":
			runAdminCLI(os.Args[2:])
			return
		}
	}

	cfg := config.Load()
	conn, err := db.Open(cfg.DBPath)
	if err != nil {
		log.Fatalf("gagal membuka database: %v", err)
	}
	defer conn.Close()

	store := storage.New(cfg.DataDir, cfg.ChunksDir, cfg.MountPoint, cfg.RequireMount)
	srv := httpapi.New(cfg, conn, store, Version)

	// Background cleanup for expired sessions, abandoned upload chunks, and 30-day trash auto-purge.
	go func() {
		ticker := time.NewTicker(1 * time.Hour)
		defer ticker.Stop()
		for range ticker.C {
			auth.DeleteExpiredSessions(conn)
			srv.Uploads.CleanupExpired()
			_, _ = trash.PurgeExpired(conn, store, time.Now().Add(-trash.RetentionDuration))
		}
	}()

	httpServer := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 15 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	go func() {
		log.Printf("kantordrive %s berjalan di http://%s (mount=%s require_mount=%v)", Version, cfg.ListenAddr, cfg.MountPoint, cfg.RequireMount)
		if err := httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("server berhenti: %v", err)
		}
	}()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	<-sigCh

	log.Println("menghentikan server...")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = httpServer.Shutdown(ctx)
}

func runAdminCLI(args []string) {
	if len(args) == 0 || args[0] != "create" {
		fmt.Fprintln(os.Stderr, "Penggunaan: kantordrive admin create --user <username> [--name <nama>] [--password-stdin]")
		os.Exit(1)
	}
	fs := flag.NewFlagSet("admin create", flag.ExitOnError)
	user := fs.String("user", "", "username admin")
	name := fs.String("name", "", "nama tampilan")
	passwordStdin := fs.Bool("password-stdin", false, "baca password dari stdin")
	quotaGB := fs.Int64("quota-gb", 50, "kuota penyimpanan dalam GB")
	_ = fs.Parse(args[1:])

	if strings.TrimSpace(*user) == "" {
		fmt.Fprintln(os.Stderr, "error: --user wajib diisi")
		os.Exit(1)
	}

	var password string
	if *passwordStdin {
		line, err := bufio.NewReader(os.Stdin).ReadString('\n')
		if err != nil && line == "" {
			fmt.Fprintln(os.Stderr, "error: gagal membaca password dari stdin")
			os.Exit(1)
		}
		password = strings.TrimRight(line, "\r\n")
	} else {
		fmt.Print("Masukkan password admin (minimal 8 karakter): ")
		line, err := bufio.NewReader(os.Stdin).ReadString('\n')
		if err != nil && line == "" {
			fmt.Fprintln(os.Stderr, "error: gagal membaca password")
			os.Exit(1)
		}
		password = strings.TrimRight(line, "\r\n")
	}

	cfg := config.Load()
	conn, err := db.Open(cfg.DBPath)
	if err != nil {
		log.Fatalf("gagal membuka database: %v", err)
	}
	defer conn.Close()

	u, err := auth.CreateUser(conn, *user, *name, password, "admin", *quotaGB*1024*1024*1024)
	if err != nil {
		log.Fatalf("gagal membuat admin: %v", err)
	}
	fmt.Printf("Admin berhasil dibuat: %s (id=%d)\n", u.Username, u.ID)
}
