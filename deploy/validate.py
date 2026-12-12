#!/usr/bin/env python3
"""Check split configuration before starting any containers; never print VPN keys."""
import configparser
import ipaddress
import pathlib
import sys


def main():
    profile, dns, *cidrs = sys.argv[1:]
    if not cidrs:
        raise ValueError("VPN_SPLIT_CIDRS must not be empty")
    for value in cidrs:
        if "/" not in value or ipaddress.IPv4Network(value).prefixlen == 0:
            raise ValueError("Use canonical IPv4 CIDRs, /32 for one IP; /0 is not allowed")
    address = ipaddress.IPv4Address(dns)
    if not address.is_global or address.is_multicast:
        raise ValueError("DNS_IP must be a public IPv4")
    if any(address in ipaddress.IPv4Network(cidr) for cidr in cidrs):
        print("Warning: DNS_IP is routed through VPN; DNS may fail when VPN is down", file=sys.stderr)

    cfg = configparser.ConfigParser(interpolation=None)
    try:
        cfg.read_string(pathlib.Path(profile).read_text(encoding="utf-8-sig"))
        if not cfg.has_section("Interface") or not cfg.has_section("Peer"):
            raise ValueError
        if not cfg["Interface"].get("PrivateKey", "").strip() or not cfg["Peer"].get("PublicKey", "").strip():
            raise ValueError
        allowed = [x.strip() for x in cfg["Peer"]["AllowedIPs"].split(",")]
        if "0.0.0.0/0" not in allowed:
            raise ValueError
        host, port = cfg["Peer"]["Endpoint"].rsplit(":", 1)
        endpoint = ipaddress.IPv4Address(host)
        if not endpoint.is_global or endpoint.is_multicast or not 1 <= int(port) <= 65535:
            raise ValueError
    except (OSError, UnicodeError, configparser.Error, KeyError, ValueError):
        raise SystemExit("VPN_CONFIG must be a readable dedicated AmneziaWG profile with keys, one Peer, AllowedIPs=0.0.0.0/0 and a public numeric IPv4 Endpoint") from None


if __name__ == "__main__":
    try:
        main()
    except ValueError as exc:
        sys.exit(f"Invalid deployment configuration: {exc}")
