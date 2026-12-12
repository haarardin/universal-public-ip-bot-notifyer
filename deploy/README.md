# Rootless Podman: IPv4 split egress

This deployment adapts the already established userspace network architecture
from [safe-space-rdp-desktop](https://github.com/haarardin/safe-space-rdp-desktop/tree/2ffbf855f5bacb374fa5e219352bc41f27f9e3bc).
The application remains unchanged. The egress gateway and pinned experimental
AmneziaWG adapter are derived from that project. No TUN device, kernel module,
NET_ADMIN, rootful Podman, host route changes, or published ports.

    notifier (internal bridge only)
        | HTTP proxy / HTTPS CONNECT
    egress gateway
        |-- direct uplink -> host Internet
        |-- internal transit -> AmneziaWG SOCKS5 adapter
                                  |-- separate VPN uplink -> VPN server

Four distinct IPv4 bridges: application and transit are internal with DNS
disabled; direct and VPN uplinks are separate external networks. The gateway
resolves A records via a configured TCP DNS server, validates them, and selects
a numeric IPv4 using the CIDR inclusion list. TLS still terminates at the
original destination, not at the proxy. The VPN adapter uses the pinned
synacker/amnezia-proxy revision from Safe Space, not an official Amnezia image.
Review its source before use.

## Requirements

Linux, rootless Podman with Netavark, make, Bash, Python 3, iproute2 and flock.
Use a dedicated AmneziaWG client profile compatible with the upstream adapter.
The host needs outbound connectivity to your VPN endpoint (UDP), DNS server
(TCP/53) and direct destinations. Building images additionally needs access to
container registries and Go/GitHub sources.

## Configuration

From the repository root:

    cp .env.example .env
    cp config.example.sh config.sh
    chmod 600 .env config.sh
    # Export an AmneziaWG profile into vpn.conf:
    chmod 600 vpn.conf

Stop any standalone notifier container or native instance first, to avoid duplicate
notifications. Fill .env with your Telegram token, chat ID and IP providers. config.sh is
trusted local Bash configuration, not a second application env file. Set
VPN_SPLIT_CIDRS to the destination IPv4 networks you actually want through VPN,
using /32 for a single IP and canonical CIDRs for subnets. An empty list or /0
is rejected. The example is not an authoritative list of Telegram IPs. Check
current A records (for example: getent ahostsv4 api.telegram.org) and select the
required ranges yourself. The proxy uses its own configured DNS, so compare
with its route logs. DNS answers and Telegram addresses can change: addresses
outside the list are direct by design.

Use a full-tunnel IPv4 profile inside the VPN adapter:
one Peer, AllowedIPs = 0.0.0.0/0 and a public numeric IPv4 Endpoint (hostname
endpoints are not accepted in this deployment). The gateway's CIDR list,
not AllowedIPs, decides which application connections use the tunnel.
Preserve all AmneziaWG-specific parameters. The config is supplied through a
Podman secret, never copied into the VPN image. Do not commit credentials.
Keep any custom VPN_CONFIG file outside the repository or in the ignored data/
directory. Podman environment settings for the bot are visible to the owning
host user; do not share container inspection output.

**Important for an IP notifier:** keep every IP provider's destination A
records outside VPN_SPLIT_CIDRS. Otherwise the provider can report the VPN
exit IP. The default route is direct relative to this deployment; if the host
already uses a VPN, its own routing may still affect the result. DNS_IP follows
the same policy; keep it outside the VPN list for direct DNS availability when
the adapter stops. Change the private /24 networks if they overlap existing
host routes or Podman networks.

## Lifecycle

    make build
    make up
    make status
    make logs
    make routes

make up checks the networks and proxy listener, but does not prove a successful
VPN handshake or Telegram delivery. The notifier retries on its normal timer.
For slow VPN connections, consider HTTP_TIMEOUT=30s in .env.
To reconfigure, run make down, edit the config, then make up.
make down removes the three containers and the deployment's VPN secret;
images and validated networks are retained. The lifecycle refuses existing
container names on startup and refuses to remove unrelated containers.
No host startup service is installed. Restart policies cover process exits;
use an explicit systemd user unit or Quadlet for startup after reboot.

## Manual verification

1. Confirm that make status lists all three running containers and make logs
   reports the first Telegram notification. Compare the reported address to a
   host request such as curl -4 --noproxy '*' https://api.ipify.org.
2. In make routes, check that provider destinations log route=direct and the
   actual Telegram destination logs route=vpn. The route log is emitted before
   dialing, not proof of success.
3. For an independent check, run a temporary curl container on the internal
   network and explicitly use the gateway. Replace the numeric proxy address
   if INTERNAL_SUBNET was customized (gateway proxy uses address .10):

       podman run --rm --network ip-notifier-internal --http-proxy=false \
         --dns 127.0.0.1 --cap-drop ALL --security-opt no-new-privileges \
         docker.io/curlimages/curl:latest \
         -x http://10.253.91.10:3128 --max-time 30 -fsS https://api.ipify.org

   Also confirm that the same internal network cannot reach a public numeric
   destination without the proxy (the following command must fail):

       podman run --rm --network ip-notifier-internal --http-proxy=false \
         --dns 127.0.0.1 --cap-drop ALL --security-opt no-new-privileges \
         docker.io/curlimages/curl:latest \
         --noproxy '*' --connect-timeout 4 --max-time 6 -fsS https://1.1.1.1/

   For VPN testing, use a known reachable HTTPS endpoint whose A records are
   in your configured VPN list, and compare the exit IP if the endpoint is an
   IP reflector. Do not add a notifier provider to the VPN list merely for
   testing unless you intentionally want the notifier to observe that exit.
4. Run make vpn-stop. Repeat the direct probe; it should still succeed when
   DNS is direct. A VPN-selected connection must fail rather than use direct
   egress. Repeat both after make vpn-start. Existing successful notifications
   are not resent merely because a VPN connection recovers.
5. Check the proxy logs for the two different routes. The gateway rejects
   local, private, reserved and host-route destinations and mixed public/private
   DNS answers. IPv6 and application UDP are not supported. The adapter's own
   encrypted VPN transport uses UDP. DNS queries use TCP.

The temporary curl image is only for manual verification, not part of the
deployment; review/pin it if you use it in a sensitive environment.
