#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$(realpath "${BASH_SOURCE[0]}")")/.."

die() { echo "$*" >&2; exit 1; }
[[ $EUID != 0 ]] || die "Run as your regular user (rootless Podman)"
# Do not use a remote Podman connection or inherit a lifecycle lock in conmon.
podman() { command podman --remote=false "$@" 9>&-; }
[[ $(podman info --format '{{.Host.Security.Rootless}}') == true ]] || die "Rootless Podman required"
[[ $(podman info --format '{{.Host.NetworkBackend}}') == netavark ]] || die "Netavark required"

INTERNAL_SUBNET=10.253.91.0/24 TRANSIT_SUBNET=10.253.92.0/24
UPLINK_SUBNET=10.253.93.0/24 VPN_UPLINK_SUBNET=10.253.94.0/24
DNS_IP=1.1.1.1 VPN_CONFIG=./vpn.conf
VPN_SPLIT_CIDRS=() EXTRA_BLOCK_CIDRS=()
[[ ! -f config.sh ]] || source config.sh

APP=ip-notifier-app
PROXY=ip-notifier-egress
VPN=ip-notifier-amnezia
INTERNAL=ip-notifier-internal
TRANSIT=ip-notifier-transit
UPLINK=ip-notifier-direct-uplink
VPN_UPLINK=ip-notifier-vpn-uplink
SECRET=ip-notifier-amnezia-config
APP_IMAGE=localhost/public-ip-notifier:local
PROXY_IMAGE=localhost/ip-notifier-egress:local
VPN_IMAGE=localhost/ip-notifier-amnezia:local
LABEL=io.public-ip-notifier.deployment
common=(--label "$LABEL=split" --restart=unless-stopped
        --user 65532:65532 --cap-drop ALL --security-opt no-new-privileges
        --read-only --http-proxy=false --no-hosts --dns 127.0.0.1
        --sysctl net.ipv4.ip_forward=0 --sysctl net.ipv6.conf.all.forwarding=0)

exists() {
    local rc
    if podman container exists "$1"; then return 0; else rc=$?; fi
    [[ $rc == 1 ]] || die "Cannot determine container state: $1"
    return 1
}
owned() {
    [[ $(podman inspect -f '{{index .Config.Labels "io.public-ip-notifier.deployment"}}' "$1") == split ]]
}
running() {
    [[ $(podman inspect -f '{{.State.Running}}' "$1") == true ]]
}
secret_exists() {
    local names
    names=$(podman secret ls --format '{{.Name}}') || die "Cannot list Podman secrets"
    grep -Fxq -- "$SECRET" <<<"$names"
}
lock_lifecycle() {
    local dir="/run/user/$(id -u)"
    [[ -d "$dir" && -O "$dir" ]] || die "Host user runtime directory required"
    exec 9>"$dir/ip-notifier-split.lock"
    flock -n 9 || die "Another deployment operation is running"
}
validate_attachment() {
    local name=$1; shift
    podman inspect -f '{{json .NetworkSettings.Networks}}' "$name" |
        python3 -c 'import json,sys; actual=set(json.load(sys.stdin)); expected=set(sys.argv[1:]); sys.exit(0 if actual==expected else "Unexpected networks: "+str(actual))' "$@"
}
remove_owned() {
    if exists "$1"; then
        owned "$1" || { echo "Refusing to remove unrelated container $1" >&2; return 1; }
        podman rm -f "$1" >/dev/null
    fi
}
cleanup() {
    local failed=0
    remove_owned "$APP" || failed=1
    remove_owned "$PROXY" || failed=1
    remove_owned "$VPN" || failed=1
    if (( failed == 0 )) && secret_exists; then
        podman secret rm "$SECRET" >/dev/null || failed=1
    fi
    return "$failed"
}
build() {
    podman build -t "$APP_IMAGE" .
    podman build -t "$PROXY_IMAGE" deploy/egress
    podman build -t "$VPN_IMAGE" deploy/amnezia
}
up() {
    [[ -f config.sh ]] || die "Copy config.example.sh to config.sh"
    [[ -s .env ]] || die "Configure .env first"
    if exists public-ip-notifier && running public-ip-notifier; then
        die "Standalone public-ip-notifier is running; stop it first to avoid duplicate notifications"
    fi
    python3 deploy/validate.py "$VPN_CONFIG" "$DNS_IP" "${VPN_SPLIT_CIDRS[@]}"
    local addresses proxy_ip vpn_ip blocked name image
    addresses=$(python3 - "$INTERNAL_SUBNET" "$TRANSIT_SUBNET" "$UPLINK_SUBNET" "$VPN_UPLINK_SUBNET" <<'PY'
import ipaddress,sys
nets=[ipaddress.IPv4Network(x) for x in sys.argv[1:]]
if any(n.prefixlen != 24 for n in nets) or any(a.overlaps(b) for i,a in enumerate(nets) for b in nets[i+1:]):
    sys.exit("Use four non-overlapping IPv4 /24 networks")
print(nets[0][10], nets[1][10])
PY
)
    read -r proxy_ip vpn_ip <<<"$addresses"
    for name in "$APP" "$PROXY" "$VPN"; do
        if exists "$name"; then die "Container $name already exists; run make down first"; fi
    done
    if secret_exists; then die "Secret $SECRET already exists; inspect it or run make down first"; fi
    for image in "$APP_IMAGE" "$PROXY_IMAGE" "$VPN_IMAGE"; do
        podman image exists "$image" || die "Missing image $image; run make build"
    done
    python3 deploy/networks.py ensure "$INTERNAL" "$INTERNAL_SUBNET" internal
    python3 deploy/networks.py ensure "$TRANSIT" "$TRANSIT_SUBNET" internal
    python3 deploy/networks.py ensure "$UPLINK" "$UPLINK_SUBNET" outbound
    python3 deploy/networks.py ensure "$VPN_UPLINK" "$VPN_UPLINK_SUBNET" outbound
    blocked=$(python3 deploy/networks.py blocks "${EXTRA_BLOCK_CIDRS[@]}")

    # Remove only this deployment's containers/secret after a partial startup.
    trap 'rc=$?; trap - EXIT; if (( rc != 0 )); then cleanup || echo "Rollback incomplete; run make down" >&2; fi; exit "$rc"' EXIT
    trap 'exit 130' INT
    trap 'exit 143' TERM
    podman secret create "$SECRET" "$VPN_CONFIG" >/dev/null
    podman run -d --name "$VPN" "${common[@]}" \
        --network "$TRANSIT:ip=$vpn_ip" --network "$VPN_UPLINK" \
        --secret "$SECRET,target=/etc/safe-space/vpn-config,uid=65532,gid=65532,mode=0400" \
        "$VPN_IMAGE" -config /etc/safe-space/vpn-config -socks-listen "$vpn_ip:1080" -http-listen "" >/dev/null
    validate_attachment "$VPN" "$TRANSIT" "$VPN_UPLINK"
    running "$VPN" || die "VPN adapter exited"
    podman run -d --name "$PROXY" "${common[@]}" \
        --network "$INTERNAL:ip=$proxy_ip" --network "$TRANSIT" --network "$UPLINK" \
        -e MODE=split -e "LISTEN=$proxy_ip:3128" -e "CLIENT_SUBNET=$INTERNAL_SUBNET" \
        -e "TRANSIT_SUBNET=$TRANSIT_SUBNET" -e "SOCKS_UPSTREAM=$vpn_ip:1080" \
        -e "DNS_IP=$DNS_IP" -e "BLOCK_CIDRS=$blocked" \
        -e "VPN_SPLIT_CIDRS=${VPN_SPLIT_CIDRS[*]}" \
        "$PROXY_IMAGE" >/dev/null
    validate_attachment "$PROXY" "$INTERNAL" "$TRANSIT" "$UPLINK"
    local ready=false i
    for ((i=0;i<30;i++)); do
        running "$PROXY" || break
        if podman exec "$PROXY" nc -z -w 1 "$proxy_ip" 3128 >/dev/null 2>&1; then ready=true; break; fi
        sleep .2
    done
    [[ $ready == true ]] || die "Egress proxy failed to listen"
    python3 deploy/split-topology.py "$PROXY" "$UPLINK" "$DNS_IP:53"
    podman run -d --name "$APP" "${common[@]}" --network "$INTERNAL" \
        --env-file .env \
        -e "HTTP_PROXY=http://$proxy_ip:3128" -e "HTTPS_PROXY=http://$proxy_ip:3128" \
        -e "http_proxy=http://$proxy_ip:3128" -e "https_proxy=http://$proxy_ip:3128" \
        -e NO_PROXY= -e no_proxy= \
        "$APP_IMAGE" >/dev/null
    validate_attachment "$APP" "$INTERNAL"
    running "$APP" || die "Notifier exited; check .env"
    trap - EXIT INT TERM
    echo "Split deployment started; verify VPN connectivity and direct public IP with logs"
}

case "${1:-}" in
    build) lock_lifecycle; build ;;
    up) lock_lifecycle; up ;;
    down) lock_lifecycle; cleanup ;;
    status) podman ps -a --filter "label=$LABEL=split" ;;
    logs) podman logs -f "$APP" ;;
    routes) podman logs -f "$PROXY" ;;
    vpn-stop) lock_lifecycle; exists "$VPN" && owned "$VPN" || die "VPN container not found"; podman stop "$VPN" ;;
    vpn-start) lock_lifecycle; exists "$VPN" && owned "$VPN" || die "VPN container not found"; podman start "$VPN" ;;
    *) die "Use make build/up/down/status/logs/routes/vpn-stop/vpn-start" ;;
esac
