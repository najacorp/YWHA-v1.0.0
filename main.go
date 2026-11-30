package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/pressly/goose/v3"
	"golang.org/x/crypto/argon2"
	_ "modernc.org/sqlite"
)

//go:embed migrations/*.sql ui/*
var assets embed.FS
var version = "dev"

const cookieName = "__Host-ywha"

type app struct {
	metricsMu  sync.Mutex
	metrics    metrics
	routeMu    sync.Mutex
	db         *sql.DB
	data       string
	loginSlots chan struct{}
	attempts   chan struct{}
}

func env(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

func openApp(ctx context.Context, data string) (*app, error) {
	if err := os.MkdirAll(data, 0750); err != nil {
		return nil, err
	}
	u := url.URL{Scheme: "file", Path: filepath.Join(data, "ywha.db")}
	u.RawQuery = "_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_txlock=immediate"
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(4)
	migrations, err := fs.Sub(assets, "migrations")
	if err != nil {
		db.Close()
		return nil, err
	}
	f, err := goose.NewProvider(goose.DialectSQLite3, db, migrations, goose.WithDisableGlobalRegistry(true))
	if err == nil {
		_, err = f.Up(ctx)
	}
	if err != nil {
		db.Close()
		return nil, err
	}
	return &app{db: db, data: data, loginSlots: make(chan struct{}, 2), attempts: make(chan struct{}, 1)}, nil
}

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stderr, nil)))
	if err := run(); err != nil {
		slog.Error("ywha", "error", err)
		os.Exit(1)
	}
}

func run() error {
	if len(os.Args) < 2 {
		return errors.New("usage: ywha web | worker | admin")
	}
	if os.Args[1] == "version" {
		fmt.Println(version)
		return nil
	}
	if os.Args[1] == "healthcheck" {
		client := &http.Client{Timeout: 1500 * time.Millisecond}
		response, err := client.Get("http://127.0.0.1:8080/healthz")
		if err != nil {
			return err
		}
		defer response.Body.Close()
		if response.StatusCode != 200 {
			return errors.New("web unavailable")
		}
		return nil
	}
	syscall.Umask(0027)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if os.Args[1] == "admin" {
		if handled, err := backupAdmin(ctx, os.Args[2:]); handled {
			return err
		}
	}
	data, err := filepath.Abs(env("YWHA_DATA", "data"))
	if err != nil {
		return err
	}
	a, err := openApp(ctx, data)
	if err != nil {
		return err
	}
	defer a.db.Close()
	switch os.Args[1] {
	case "web":
		go a.measuring(ctx)
		addr := env("YWHA_LISTEN", "127.0.0.1:8080")
		l, err := net.Listen("tcp", addr)
		if err != nil {
			return err
		}
		s := &http.Server{Handler: a.routes(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Minute, IdleTimeout: 60 * time.Second}
		go func() {
			<-ctx.Done()
			end, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = s.Shutdown(end)
		}()
		slog.Info("web ready", "address", l.Addr().String())
		if err := s.Serve(l); !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	case "worker":
		return a.worker(ctx)
	case "admin":
		if len(os.Args) != 3 {
			return errors.New("usage: ywha admin claim-token | reset-password")
		}
		switch os.Args[2] {
		case "claim-token":
			tok, err := a.issueClaim(ctx)
			if err == nil {
				fmt.Println(tok)
			}
			return err
		case "reset-password":
			r := bufio.NewReader(io.LimitReader(os.Stdin, 1024))
			pw, err := r.ReadString('\n')
			if err != nil && !errors.Is(err, io.EOF) {
				return err
			}
			return a.reset(ctx, strings.TrimSuffix(pw, "\n"))
		}
	}
	return errors.New("unknown command")
}

func token() string { return hex.EncodeToString(randBytes(32)) }
func randBytes(n int) []byte {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return b
}
func hash(s string) []byte { h := sha256.Sum256([]byte(s)); return h[:] }
func passwordHash(pw string, salt []byte) []byte {
	return argon2.IDKey([]byte(pw), salt, 3, 64*1024, 2, 32)
}
func validPassword(pw string) bool { return len([]rune(pw)) >= 12 && len(pw) <= 512 }

var errUnavailable = errors.New("claim unavailable")
var errCredentials = errors.New("invalid credentials")

func (a *app) issueClaim(ctx context.Context) (string, error) {
	t := token()
	result, err := a.db.ExecContext(ctx, `INSERT INTO claim SELECT 1,? WHERE NOT EXISTS(SELECT 1 FROM owner)
 ON CONFLICT(id) DO UPDATE SET digest=excluded.digest`, hash(t))
	if err != nil {
		return "", err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return "", err
	}
	if n != 1 {
		return "", errUnavailable
	}
	return t, nil
}

func (a *app) claim(ctx context.Context, t, user, pw, lang string) (string, error) {
	if len(t) != 64 || len(user) < 1 || len(user) > 80 || !validPassword(pw) || (lang != "pt-BR" && lang != "en") {
		return "", errCredentials
	}
	var digest []byte
	if err := a.db.QueryRowContext(ctx, "SELECT digest FROM claim WHERE id=1").Scan(&digest); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", errUnavailable
		}
		return "", err
	}
	if subtle.ConstantTimeCompare(hash(t), digest) != 1 {
		return "", errCredentials
	}
	salt := randBytes(16)
	derived := passwordHash(pw, salt)
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, "DELETE FROM claim WHERE id=1 AND digest=?", digest)
	if err != nil {
		return "", err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return "", err
	}
	if n != 1 {
		return "", errUnavailable
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO owner VALUES(1,?,?,?,?)", user, derived, salt, lang); err != nil {
		return "", err
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO audit(event) VALUES('claim')"); err != nil {
		return "", err
	}
	t = token()
	if _, err = tx.ExecContext(ctx, "INSERT INTO sessions VALUES(?,?)", hash(t), time.Now().Add(12*time.Hour).Unix()); err != nil {
		return "", err
	}
	return t, tx.Commit()
}

func (a *app) login(ctx context.Context, user, pw string) (string, error) {
	if len(pw) > 512 {
		return "", errCredentials
	}
	var savedUser string
	var digest, salt []byte
	err := a.db.QueryRowContext(ctx, "SELECT username,password,salt FROM owner WHERE id=1").Scan(&savedUser, &digest, &salt)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	if salt == nil {
		salt = make([]byte, 16)
	}
	candidate := passwordHash(pw, salt)
	if subtle.ConstantTimeCompare(candidate, digest) != 1 || user != savedUser {
		return "", errCredentials
	}
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "DELETE FROM sessions WHERE expires<=unixepoch()"); err != nil {
		return "", err
	}
	t := token()
	res, err := tx.ExecContext(ctx, "INSERT INTO sessions SELECT ?,? FROM owner WHERE id=1 AND password=?", hash(t), time.Now().Add(12*time.Hour).Unix(), digest)
	if err != nil {
		return "", err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return "", err
	}
	if n != 1 {
		return "", errCredentials
	}
	return t, tx.Commit()
}
func (a *app) reset(ctx context.Context, pw string) error {
	if !validPassword(pw) {
		return errors.New("password: 12 characters minimum; 512 bytes maximum")
	}
	salt := randBytes(16)
	derived := passwordHash(pw, salt)
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, "UPDATE owner SET password=?,salt=? WHERE id=1", derived, salt)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return errUnavailable
	}
	if _, err = tx.ExecContext(ctx, "DELETE FROM sessions"); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO audit(event) VALUES('reset_password')"); err != nil {
		return err
	}
	return tx.Commit()
}
