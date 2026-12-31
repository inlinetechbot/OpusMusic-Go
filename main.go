package main

/*
#include "glibc_compatibility.h"
*/
import "C"

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/Laky-64/gologging"
	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"

	"opusmusic-go/internal/bot"
	"opusmusic-go/internal/calls"
	"opusmusic-go/internal/config"
	"opusmusic-go/internal/db"
	"opusmusic-go/internal/lang"
	"opusmusic-go/internal/queue"
	"opusmusic-go/internal/youtube"
)

func main() {
	logFile, _ := os.OpenFile("log.txt", os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if logFile != nil {
		defer logFile.Close()
		mw := io.MultiWriter(os.Stdout, logFile)
		slog.SetDefault(slog.New(slog.NewTextHandler(mw, &slog.HandlerOptions{Level: slog.LevelInfo})))
	}
	gologging.SetLevel(gologging.WarnLevel)

	cfg, err := config.Load()
	if err != nil {
		slog.Error("Config error", "error", err)
		os.Exit(1)
	}

	startHTTPHealthServer(cfg.Port)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGABRT)
	defer stop()

	database, err := db.Connect(ctx, cfg.MongoURL, cfg.LangCode, cfg.OwnerIDs)
	if err != nil {
		slog.Error("MongoDB connection failed", "error", err)
		os.Exit(1)
	}
	defer func() {
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = database.Close(shutCtx)
	}()
	slog.Info("MongoDB connected")

	langs, err := lang.New("locales", cfg.LangCode)
	if err != nil {
		slog.Error("Failed to load locales", "error", err)
		os.Exit(1)
	}

	b, err := gotgbot.NewBot(cfg.BotToken, &gotgbot.BotOpts{
		BotClient: &gotgbot.BaseBotClient{
			Client: http.Client{Timeout: 25 * time.Second},
			DefaultRequestOpts: &gotgbot.RequestOpts{
				Timeout: 15 * time.Second,
			},
		},
	})
	if err != nil {
		slog.Error("Failed to start bot client", "error", err)
		os.Exit(1)
	}
	if _, err := b.SendMessage(cfg.LoggerID, "Bot Started", nil); err != nil {
		slog.Error("Bot failed to access LOGGER_ID", "logger_id", cfg.LoggerID, "error", err)
		os.Exit(1)
	}
	slog.Info("Bot started", "username", b.Username)

	qMgr := queue.New()
	callMgr := calls.NewManager(cfg, database, qMgr)
	if err := callMgr.Boot(); err != nil {
		slog.Error("Failed to boot assistant clients", "error", err)
		os.Exit(1)
	}
	defer callMgr.Close()

	ytClient := youtube.New(cfg, database, b)
	ytClient.SetCacheStorage(callMgr)
	ytClient.LogVersion()
	if len(cfg.CookiesURL) > 0 {
		go ytClient.SaveCookies(ctx, cfg.CookiesURL)
	}

	app := bot.NewApp(cfg, b, database, langs, qMgr, ytClient, callMgr)

	dispatcher := ext.NewDispatcher(&ext.DispatcherOpts{
		Error: func(_ *gotgbot.Bot, _ *ext.Context, err error) ext.DispatcherAction {
			slog.Warn("Handler error", "error", err)
			return ext.DispatcherActionNoop
		},
		MaxRoutines: ext.DefaultMaxRoutines,
	})
	app.RegisterHandlers(dispatcher)
	app.StartBackgroundTasks(ctx)

	updater := ext.NewUpdater(dispatcher, nil)
	if err := updater.StartPolling(b, &ext.PollingOpts{
		DropPendingUpdates: true,
		GetUpdatesOpts: &gotgbot.GetUpdatesOpts{
			Timeout: 15,
			RequestOpts: &gotgbot.RequestOpts{
				Timeout: 20 * time.Second,
			},
		},
	}); err != nil {
		slog.Error("Failed to start polling", "error", err)
		os.Exit(1)
	}

	slog.Info("OpusMusic-Go is running")
	<-ctx.Done()
	slog.Info("Shutting down...")
	_ = updater.Stop()
}

func startHTTPHealthServer(port string) {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("Bot is running"))
	})
	srv := &http.Server{
		Addr:              ":" + port,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}
	go func() {
		slog.Info("HTTP health check server started", "port", port)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			slog.Warn("HTTP server error", "error", err)
		}
	}()
}
