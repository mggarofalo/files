// Command files serves a small personal file store. Configuration comes from
// the environment; see deploy/compose.yaml.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"
	_ "time/tzdata" // the image has no zoneinfo; TZ still works

	"github.com/mggarofalo/files/internal/auth"
	"github.com/mggarofalo/files/internal/blob"
	"github.com/mggarofalo/files/internal/meta"
	"github.com/mggarofalo/files/internal/store"
	"github.com/mggarofalo/files/internal/web"
)

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	if len(os.Args) > 1 && os.Args[1] == "healthcheck" {
		os.Exit(healthcheck())
	}
	if err := run(log); err != nil {
		log.Error("fatal", "err", err)
		os.Exit(1)
	}
}

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// healthcheck lets the scratch image check itself (no curl or wget inside).
func healthcheck() int {
	addr := env("LISTEN_ADDR", ":8080")
	if strings.HasPrefix(addr, ":") {
		addr = "127.0.0.1" + addr
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+addr+"/healthz", nil)
	if err != nil {
		return 1
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return 1
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return 1
	}
	return 0
}

func run(log *slog.Logger) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	dbURL := os.Getenv("DATABASE_URL")
	if dbURL == "" {
		return errors.New("DATABASE_URL is required")
	}
	maxMB, err := strconv.ParseInt(env("MAX_UPLOAD_MB", "100"), 10, 64)
	if err != nil || maxMB <= 0 {
		return fmt.Errorf("MAX_UPLOAD_MB: %q is not a positive number", os.Getenv("MAX_UPLOAD_MB"))
	}

	guard, err := newGuard(ctx, log)
	if err != nil {
		return err
	}

	db, err := meta.Open(ctx, dbURL)
	if err != nil {
		return fmt.Errorf("database: %w", err)
	}
	defer db.Close()
	blobs, err := blob.NewS3(ctx, blob.S3Config{
		Endpoint:  env("S3_ENDPOINT", "s3mock:9090"),
		Bucket:    env("S3_BUCKET", "files"),
		AccessKey: env("S3_ACCESS_KEY", "files"),
		SecretKey: env("S3_SECRET_KEY", "files"),
		UseSSL:    env("S3_USE_SSL", "false") == "true",
	})
	if err != nil {
		return fmt.Errorf("object storage: %w", err)
	}

	srv := &web.Server{
		Store:     store.New(db, blobs, log),
		PublicURL: os.Getenv("PUBLIC_URL"),
		MaxUpload: maxMB << 20,
		Log:       log,
	}
	hs := &http.Server{
		Addr:              env("LISTEN_ADDR", ":8080"),
		Handler:           guard.Wrap(srv.Handler()),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}
	errc := make(chan error, 1)
	go func() { errc <- hs.ListenAndServe() }()
	log.Info("listening", "addr", hs.Addr, "cloudflare_access", guard.Access != nil, "local_token", guard.LocalToken != "")

	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	return hs.Shutdown(shutdown)
}

// newGuard reads the two ways in. With neither configured it refuses to start.
func newGuard(ctx context.Context, log *slog.Logger) (*auth.Guard, error) {
	g := &auth.Guard{Public: web.Public, Log: log}
	if team := os.Getenv("CF_ACCESS_TEAM_DOMAIN"); team != "" {
		issuer := "https://" + team
		var emails []string
		for _, e := range strings.Split(os.Getenv("ALLOWED_EMAILS"), ",") {
			if e = strings.TrimSpace(e); e != "" {
				emails = append(emails, e)
			}
		}
		a, err := auth.NewAccess(ctx, issuer, issuer+"/cdn-cgi/access/certs", os.Getenv("CF_ACCESS_AUD"), emails)
		if err != nil {
			return nil, err
		}
		g.Access = a
	}
	if f := os.Getenv("LOCAL_TOKEN_FILE"); f != "" {
		b, err := os.ReadFile(f) //nolint:gosec // the path is operator configuration
		if err != nil {
			return nil, fmt.Errorf("LOCAL_TOKEN_FILE: %w", err)
		}
		g.LocalToken = strings.TrimSpace(string(b))
		if len(g.LocalToken) < 32 {
			return nil, errors.New("the local token must be at least 32 characters")
		}
	}
	if g.Access == nil && g.LocalToken == "" {
		return nil, errors.New("no authentication configured (CF_ACCESS_* or LOCAL_TOKEN_FILE); refusing to serve")
	}
	return g, nil
}
