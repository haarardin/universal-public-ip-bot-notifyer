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
Use trusted HTTPS providers that return only the client's public IPv4.
HTTP is supported for local/manual checks, but can be modified in transit.
URLs may redirect, but HTTPS-to-HTTP downgrades are rejected. A native launch loads .env from the current working directory;
existing environment variables take precedence.

## Run as a binary

Use Go 1.23 or later (prefer a currently supported Go release).

    go mod download
    mkdir -p bin
    go build -mod=readonly -trimpath -o bin/notifier .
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
The restart policy handles process exits; use a systemd user unit or Quadlet
for reliable startup after host reboot.

## Split routing through AmneziaWG (rootless Podman)

For selective VPN routing, use the bundled deployment instead of the standalone
container above. See [deployment guide](deploy/README.md).

    cp config.example.sh config.sh
    # configure VPN_SPLIT_CIDRS and place your AmneziaWG profile in vpn.conf
    chmod 600 config.sh vpn.conf
    make build
    make up
    make logs

The notifier has only an internal network and sends HTTP(S) via a dedicated
CIDR-aware egress proxy. Selected IPv4 destinations use the AmneziaWG adapter;
all other permitted destinations use the direct uplink. No VPN-to-direct
fallback, no host route changes, no privileged containers.

## Behavior

- Check immediately on startup, then wait CHECK_INTERVAL after each check.
- Query providers in order, stopping at the first successful usable IPv4.
  A timeout, non-2xx response, oversized body, missing public IPv4 or ambiguous
  response triggers fallback. Each cycle restarts at the first provider.
- Search the raw response body with a regular expression regardless of content
  type (plain text, JSON, HTML, etc.); validate candidates with net/netip.
  Skip invalid IPv4, private, loopback, link-local, multicast, unspecified,
  shared CGNAT, documentation, benchmarking and reserved address ranges.
  Repetitions of the same public IPv4 are accepted; two different public IPv4
  candidates cause fallback instead of guessing. This is not a guarantee of
  global routability or that the provider returned the actual client address.
  Arbitrary pages containing unrelated addresses are unsuitable as providers.
- Resolve through IPv4 TCP connections. A VPN, NAT or configured HTTP proxy
  may cause the observed address to be that of the egress gateway.
- Send only the first detected address and subsequent changes. Remember the
  last successfully notified IP in RAM; retry on the next check if Telegram
  fails. If Telegram returns a rate limit with retry_after, wait at least
  that long before another send. If all IP providers fail, retain the previous
  state. Only the latest observed address is considered on each check; this
  is not an event journal. An ambiguous Telegram timeout may cause a duplicate.
- HTTP_TIMEOUT applies separately to each provider request and Telegram send.
  No overlapping checks. SIGINT and SIGTERM cancel ongoing requests.
- Restarting clears the in-memory state, so the first successful check
  sends a new startup notification.

Dependencies: go-telegram/bot and joho/godotenv. Everything else uses the Go
standard library.
