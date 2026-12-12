package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/netip"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/go-telegram/bot"
)

func main() {
	cfg, err := loadConfig()
	if err != nil {
		slog.Error("invalid configuration", "error", err)
		os.Exit(1)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// No getUpdates, webhook or initial network call: this bot only sends messages.
	telegram, err := bot.New(cfg.token,
		bot.WithSkipGetMe(),
		bot.WithHTTPClient(cfg.timeout, &http.Client{Timeout: cfg.timeout}),
	)
	if err != nil {
		slog.Error("cannot initialize Telegram bot")
		os.Exit(1)
	}

	ipResolver := newResolver(cfg.providers, cfg.timeout)
	defer ipResolver.client.CloseIdleConnections()

	slog.Info("IP monitor started", "interval", cfg.interval, "providers", len(cfg.providers))
	monitor(ctx, cfg, ipResolver, telegram)
	slog.Info("IP monitor stopped")
}

func monitor(ctx context.Context, cfg config, r *resolver, telegram *bot.Bot) {
	var lastNotifiedIP netip.Addr

	check := func() {
		ip, err := r.resolve(ctx)
		if err != nil {
			if ctx.Err() == nil {
				slog.Warn("IP check failed", "error", err)
			}
			return
		}
		if ip == lastNotifiedIP {
			return
		}

		message := fmt.Sprintf("Public IPv4: %s", ip)
		if lastNotifiedIP.IsValid() {
			message = fmt.Sprintf("Public IPv4 changed: %s → %s", lastNotifiedIP, ip)
		}

		sendCtx, cancel := context.WithTimeout(ctx, cfg.timeout)
		defer cancel()
		_, err = telegram.SendMessage(sendCtx, &bot.SendMessageParams{
			ChatID: cfg.chatID,
			Text:   message,
		})
		if err != nil {
			if ctx.Err() == nil {
				// Telegram request errors may contain the bot token.
				slog.Warn("Telegram notification failed; will retry on next check",
					"error", strings.ReplaceAll(err.Error(), cfg.token, "[REDACTED]"))
			}
			return
		}

		lastNotifiedIP = ip
		slog.Info("notification sent", "ip", ip)
	}

	// Run immediately and then wait the configured interval after each check.
	// Checks never overlap, including when several providers time out.
	for ctx.Err() == nil {
		check()
		timer := time.NewTimer(cfg.interval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}
