package main

import (
	"context"
	"flag"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"runtime/debug"
	"syscall"
	"time"

	"github.com/reynboo/nodos/internal/api"
	"github.com/reynboo/nodos/internal/auth"
	"github.com/reynboo/nodos/internal/crypto"
	"github.com/reynboo/nodos/internal/hub"
	"github.com/reynboo/nodos/internal/store"
	"github.com/reynboo/nodos/web"
)

func main() {
	addr := flag.String("addr", envOr("NODOS_ADDR", ":8080"), "HTTP listen address")
	dataDir := flag.String("data-dir", envOr("NODOS_DATA_DIR", "./data"), "Directory for SQLite DB and master key")
	flag.Parse()

	if os.Getenv("GOMEMLIMIT") == "" {
		debug.SetMemoryLimit(24 << 20)
	}
	if os.Getenv("GOGC") == "" {
		debug.SetGCPercent(50)
	}

	log := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))

	vault, err := crypto.LoadOrCreateVault(*dataDir)
	if err != nil {
		log.Error("failed to initialize encryption vault", "err", err)
		os.Exit(1)
	}

	st, err := store.Open(*dataDir + "/nodos.db")
	if err != nil {
		log.Error("failed to open store", "err", err)
		os.Exit(1)
	}
	defer st.Close()

	tm := auth.NewTokenManager(vault.SigningKey())
	h := hub.New(st, log)

	distFS, err := web.DistFS()
	if err != nil {
		log.Warn("embedded web dist missing; serving API only", "err", err)
		distFS = nil
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if st.SeedWarning != "" {
		log.Warn(st.SeedWarning)
	}
	if st.InitialAdminPasswordFile != "" {
		log.Warn("created the owner account with a generated password; read it from this file, log in, then change it in Account Security",
			"file", st.InitialAdminPasswordFile)
	}

	srv := api.NewServer(st, h, vault, tm, log, distFS)
	srv.Start(ctx)
	httpSrv := &http.Server{
		Addr:              *addr,
		Handler:           srv.Router(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}

	go func() {
		log.Info("nodos control plane listening", "addr", *addr, "data_dir", *dataDir)
		if err := httpSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Error("http server error", "err", err)
			os.Exit(1)
		}
	}()

	<-ctx.Done()
	log.Info("shutting down control plane")
	shCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = httpSrv.Shutdown(shCtx)
}

func envOr(k, fallback string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return fallback
}
