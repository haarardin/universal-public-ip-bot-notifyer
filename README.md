# universal-public-ip-bot-notifyer

A small Go service that sends your public IPv4 address to a private Telegram chat
on startup and whenever the last successfully notified address changes.
No database, persistent state, incoming Telegram commands or listening ports.

## Configuration

Create a bot using [@BotFather](https://t.me/BotFather), open its chat and send
/start. Obtain your numeric private chat ID from the bot's getUpdates response
(message.chat.id). Keep the token secret.

Copy the example and edit it:

    cp .env.example .env
    chmod 600 .env

| Variable | Required | Default |
| --- | --- | --- |
| TELEGRAM_BOT_TOKEN | Yes | |
| TELEGRAM_CHAT_ID | Yes | |
| IP_PROVIDERS | Yes | |
| CHECK_INTERVAL | No | 60s |
| HTTP_TIMEOUT | No | 10s |

IP_PROVIDERS is a comma-separated ordered list of HTTP(S) URLs.
Use HTTPS for real providers. Prefer endpoints that return only the client's
public IPv4. A native launch loads .env from the current working directory;
existing environment variables take precedence.

## Run as a binary

Use Go 1.23 or later (prefer a currently supported Go release).

    go mod download
    go build -trimpath -o bin/notifier .
    ./bin/notifier

## Run with rootless Podman

    podman build -t localhost/public-ip-notifier:local .
    podman run -d --name public-ip-notifier \
      --restart=unless-stopped \
      --env-file .env \
      --read-only --cap-drop=ALL \
      --security-opt=no-new-privileges \
      localhost/public-ip-notifier:local

    podman logs -f public-ip-notifier

No volumes or published ports are necessary. Configuration is injected at
container creation, so recreate the container after changing .env.

## Behavior

- Check immediately on startup, then wait CHECK_INTERVAL after each check.
- Query providers in order, stopping at the first successful usable IPv4.
  A timeout, non-2xx response, oversized body or missing IPv4 triggers fallback.
- Search the raw response body with a regular expression regardless of content
  type (plain text, JSON, HTML, etc.); validate candidates with net/netip.
  Skip invalid IPv4, private, loopback, link-local, multicast, unspecified and
  shared CGNAT addresses. This is not a full global-routability validation.
  If a response contains several valid candidates, the first usable one wins;
  arbitrary pages containing unrelated addresses are unsuitable as providers.
- Resolve through IPv4 TCP connections. A VPN, NAT or configured HTTP proxy
  may cause the observed address to be that of the egress gateway.
- Send only the first detected address and subsequent changes. Remember the
  last successfully notified IP in RAM; retry on the next check if Telegram
  fails. If all IP providers fail, retain the previous state.
- HTTP_TIMEOUT applies separately to each provider request and Telegram send.
  No overlapping checks. SIGINT and SIGTERM cancel ongoing requests.
- Restarting clears the in-memory state, so the first successful check
  sends a new startup notification.

Dependencies: go-telegram/bot and joho/godotenv. Everything else uses the Go
standard library.
