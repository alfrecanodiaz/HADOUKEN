package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"agente-hadoken/backend/internal/alerts"
	"agente-hadoken/backend/internal/config"
	"agente-hadoken/backend/internal/httpapi"
	"agente-hadoken/backend/internal/market"
	"agente-hadoken/backend/internal/notify"
	"agente-hadoken/backend/internal/security"
	"agente-hadoken/backend/internal/storage"
)

func main() {
	if err := run(); err != nil {
		slog.Error("el servidor se detuvo", "error", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	slog.SetDefault(newLogger(cfg))

	store, err := storage.Open(cfg.DatabaseDSN())
	if err != nil {
		return err
	}
	defer store.Close()
	version, _ := store.SchemaVersion(context.Background())
	slog.Info("base de datos lista", "motor", store.Dialect(), "migracion", version)

	auth, err := security.New(cfg.User, cfg.Password, cfg.CookieSecure, store)
	if err != nil {
		return err
	}

	syncer := market.NewSyncer(store, cfg)
	engine, err := newAlerts(cfg, store, syncer)
	if err != nil {
		return err
	}
	syncer.SetAlerts(engine)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	syncer.Start(ctx)

	server := &http.Server{
		Addr:              cfg.BindAddress,
		Handler:           httpapi.New(store, auth, syncer, cfg.AllowSignup, engine),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
		ErrorLog:          slog.NewLogLogger(slog.Default().Handler(), slog.LevelWarn),
	}

	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdownCtx); err != nil {
			slog.Error("cierre del servidor", "error", err)
		}
	}()

	slog.Info("Hadouken escuchando", "addr", cfg.BindAddress)
	if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func newLogger(cfg config.Config) *slog.Logger {
	var level slog.Level
	_ = level.UnmarshalText([]byte(cfg.LogLevel))
	options := &slog.HandlerOptions{Level: level}
	if cfg.LogFormat == "json" {
		return slog.New(slog.NewJSONHandler(os.Stdout, options))
	}
	return slog.New(slog.NewTextHandler(os.Stdout, options))
}

// newAlerts arma las alertas con los canales configurados. Sin claves VAPID ni
// token de Telegram el motor queda apagado y la interfaz oculta la función.
func newAlerts(cfg config.Config, store *storage.Store, syncer *market.Syncer) (*alerts.Engine, error) {
	var push *notify.WebPush
	if cfg.PushConfigured() {
		vapid, err := notify.ParseVAPID(cfg.VAPIDPublicKey, cfg.VAPIDPrivateKey, cfg.VAPIDSubject)
		if err != nil {
			return nil, err
		}
		push = notify.NewWebPush(vapid, cfg.WebPushExtraHosts)
	}
	var telegram *notify.Telegram
	if cfg.TelegramBotToken != "" {
		telegram = notify.NewTelegram(cfg.TelegramAPIBase, cfg.TelegramBotToken)
	}
	engine := alerts.New(store, push, telegram, cfg.PublicBaseURL, func() string {
		if source := syncer.Status().MarketSource; source != "" {
			return source
		}
		return "CoinGecko"
	})
	slog.Info("alertas", "web_push", push != nil, "telegram", telegram != nil)
	return engine, nil
}
