package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/netip"
	"os"
	"os/signal"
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
	telegramClient := &http.Client{
		Timeout: cfg.timeout,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	defer telegramClient.CloseIdleConnections()

	telegram, err := bot.New(cfg.token,
		bot.WithSkipGetMe(),
		bot.WithHTTPClient(cfg.timeout, telegramClient),
		bot.WithErrorsHandler(func(err error) {
			slog.Warn("Telegram client error", "reason", telegramErrorReason(err))
		}),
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
	var nextSendAfter time.Time

	check := func() {
		ip, err := r.resolve(ctx)
		if err != nil {
			if ctx.Err() == nil {
				slog.Warn("IP check failed", "error", err)
			}
			return
		}
		if ip == lastNotifiedIP || time.Now().Before(nextSendAfter) || ctx.Err() != nil {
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
				var rateLimit *bot.TooManyRequestsError
				if errors.As(err, &rateLimit) && rateLimit.RetryAfter > 0 {
					nextSendAfter = time.Now().Add(time.Duration(rateLimit.RetryAfter) * time.Second)
					slog.Warn("Telegram rate limited", "retry_after_seconds", rateLimit.RetryAfter)
				} else {
					slog.Warn("Telegram notification failed; will retry",
						"reason", telegramErrorReason(err))
				}
			}
			return
		}

		nextSendAfter = time.Time{}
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

// Never log raw Telegram errors: URLs, response bodies and descriptions may
// contain credentials or other sensitive values.
func telegramErrorReason(err error) string {
	switch {
	case errors.Is(err, bot.ErrorUnauthorized), errors.Is(err, bot.ErrorNotFound):
		return "invalid bot token or API endpoint"
	case errors.Is(err, bot.ErrorForbidden):
		return "bot blocked or chat not accessible"
	case errors.Is(err, bot.ErrorBadRequest):
		return "invalid request or chat ID"
	case errors.Is(err, context.DeadlineExceeded):
		return "request timeout"
	case errors.Is(err, context.Canceled):
		return "request canceled"
	default:
		return "Telegram API or transport error"
	}
}
