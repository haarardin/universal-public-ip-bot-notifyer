package main

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/joho/godotenv"
)

// Telegram bot tokens consist of a numeric bot ID and a URL-safe secret.
var tokenPattern = regexp.MustCompile("^[0-9]+:[A-Za-z0-9_-]+$")

type config struct {
	token     string
	chatID    int64
	providers []*url.URL
	interval  time.Duration
	timeout   time.Duration
}

func loadConfig() (config, error) {
	var cfg config
	if err := godotenv.Load(); err != nil && !errors.Is(err, os.ErrNotExist) {
		return cfg, errors.New("cannot read .env file")
	}

	cfg.token = strings.TrimSpace(os.Getenv("TELEGRAM_BOT_TOKEN"))
	if !tokenPattern.MatchString(cfg.token) {
		return cfg, errors.New("TELEGRAM_BOT_TOKEN must be a valid bot token (numeric ID:secret)")
	}

	chatID, err := strconv.ParseInt(strings.TrimSpace(os.Getenv("TELEGRAM_CHAT_ID")), 10, 64)
	if err != nil || chatID <= 0 {
		return cfg, errors.New("TELEGRAM_CHAT_ID must be a positive numeric private chat ID")
	}
	cfg.chatID = chatID

	for _, raw := range strings.Split(os.Getenv("IP_PROVIDERS"), ",") {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		u, err := url.Parse(raw)
		if err != nil || u.Hostname() == "" || u.User != nil ||
			(u.Scheme != "https" && u.Scheme != "http") {
			return cfg, fmt.Errorf("invalid HTTP(S) URL in IP_PROVIDERS (entry %d)", len(cfg.providers)+1)
		}
		cfg.providers = append(cfg.providers, u)
	}
	if len(cfg.providers) == 0 {
		return cfg, errors.New("IP_PROVIDERS must contain at least one URL")
	}

	cfg.interval, err = durationEnv("CHECK_INTERVAL", time.Minute)
	if err != nil {
		return cfg, err
	}
	cfg.timeout, err = durationEnv("HTTP_TIMEOUT", 10*time.Second)
	if err != nil {
		return cfg, err
	}
	return cfg, nil
}

func durationEnv(name string, fallback time.Duration) (time.Duration, error) {
	value := strings.TrimSpace(os.Getenv(name))
	if value == "" {
		return fallback, nil
	}
	d, err := time.ParseDuration(value)
	if err != nil || d <= 0 {
		return 0, fmt.Errorf("%s must be a positive Go duration (e.g. 30s or 5m)", name)
	}
	return d, nil
}
