# Trusted shell configuration for the Podman deployment only.
# Keep these four networks distinct from the host and other Podman projects.
INTERNAL_SUBNET=10.253.91.0/24
TRANSIT_SUBNET=10.253.92.0/24
UPLINK_SUBNET=10.253.93.0/24
VPN_UPLINK_SUBNET=10.253.94.0/24

# Only these destination IPv4 CIDRs go through VPN; everything else permitted
# goes directly. Use /32 for a single IP. Empty list is rejected.
# Add the actual addresses/ranges you want to route through AmneziaWG.
VPN_SPLIT_CIDRS=(
    # "149.154.167.220/32" # example only; verify api.telegram.org A records
)

# Public TCP DNS server used by the egress proxy; follows the same CIDR policy.
DNS_IP=1.1.1.1
# A dedicated full-tunnel AmneziaWG profile, with a numeric IPv4 Endpoint.
VPN_CONFIG=./vpn.conf
# Optional extra destinations to deny in BOTH routes.
EXTRA_BLOCK_CIDRS=()
