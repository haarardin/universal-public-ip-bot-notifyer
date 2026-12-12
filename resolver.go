package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"time"
)

const maxResponseSize = 1 << 20 // 1 MiB

// Match entire dotted numeric sequences, rather than a substring of an
// invalid address such as 999.1.2.3 or a longer dotted sequence.
var ipv4Pattern = regexp.MustCompile("\\b[0-9]+(?:\\.[0-9]+){3,}\\b")
// IsGlobalUnicast alone also accepts some special-purpose IPv4 blocks.
var nonPublicPrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),      // this network
	netip.MustParsePrefix("100.64.0.0/10"),  // shared address space
	netip.MustParsePrefix("192.0.0.0/24"),   // protocol assignments (exceptions below)
	netip.MustParsePrefix("192.0.2.0/24"),   // TEST-NET-1
	netip.MustParsePrefix("192.88.99.0/24"), // deprecated 6to4 relay
	netip.MustParsePrefix("198.18.0.0/15"),  // benchmarking
	netip.MustParsePrefix("198.51.100.0/24"), // TEST-NET-2
	netip.MustParsePrefix("203.0.113.0/24"),  // TEST-NET-3
	netip.MustParsePrefix("240.0.0.0/4"),    // reserved
}

func isPublicIPv4(ip netip.Addr) bool {
	if !ip.Is4() || !ip.IsGlobalUnicast() || ip.IsPrivate() {
		return false
	}
	// The two globally reachable anycast exceptions in 192.0.0.0/24.
	if ip == netip.AddrFrom4([4]byte{192, 0, 0, 9}) ||
		ip == netip.AddrFrom4([4]byte{192, 0, 0, 10}) {
		return true
	}
	for _, prefix := range nonPublicPrefixes {
		if prefix.Contains(ip) {
			return false
		}
	}
	return true
}

type resolver struct {
	client    *http.Client
	providers []*url.URL
}

func newResolver(providers []*url.URL, timeout time.Duration) *resolver {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	dialer := &net.Dialer{Timeout: timeout, KeepAlive: 30 * time.Second}
	// Prefer a real IPv4 egress even on dual-stack hosts.
	transport.DialContext = func(ctx context.Context, _, addr string) (net.Conn, error) {
		return dialer.DialContext(ctx, "tcp4", addr)
	}

	return &resolver{
		client: &http.Client{
			Transport: transport,
			Timeout:   timeout,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) >= 10 {
					return errors.New("too many redirects")
				}
				if req.URL.Scheme != "https" && req.URL.Scheme != "http" {
					return errors.New("unsupported redirect scheme")
				}
				if via[len(via)-1].URL.Scheme == "https" && req.URL.Scheme != "https" {
					return errors.New("HTTPS downgrade refused")
				}
				// Do not leak provider URLs (including query credentials) via Referer.
				req.Header.Del("Referer")
				return nil
			},
		},
		providers: providers,
	}
}

func extractIPv4(body []byte) (netip.Addr, error) {
	var found netip.Addr
	for _, match := range ipv4Pattern.FindAll(body, -1) {
		ip, err := netip.ParseAddr(string(match))
		if err != nil || !isPublicIPv4(ip) {
			continue
		}
		if found.IsValid() && found != ip {
			return netip.Addr{}, errors.New("ambiguous response: multiple public IPv4 addresses")
		}
		found = ip
	}
	if !found.IsValid() {
		return netip.Addr{}, errors.New("no usable public IPv4 address in response")
	}
	return found, nil
}

func (r *resolver) resolve(ctx context.Context) (netip.Addr, error) {
	for _, provider := range r.providers {
		if err := ctx.Err(); err != nil {
			return netip.Addr{}, err
		}
		ip, err := r.fetch(ctx, provider)
		if err == nil {
			slog.Debug("resolved IPv4", "provider", provider.Hostname(), "ip", ip)
			return ip, nil
		}
		if ctx.Err() != nil {
			return netip.Addr{}, ctx.Err()
		}
		// Avoid printing full provider URLs, which may contain secrets.
		slog.Warn("IP provider failed", "provider", provider.Hostname(), "error", err)
	}
	if err := ctx.Err(); err != nil {
		return netip.Addr{}, err
	}
	return netip.Addr{}, errors.New("all IP providers failed")
}

func (r *resolver) fetch(ctx context.Context, provider *url.URL) (netip.Addr, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, provider.String(), nil)
	if err != nil {
		return netip.Addr{}, errors.New("cannot create request")
	}
	req.Header.Set("Cache-Control", "no-cache, no-store")
	resp, err := r.client.Do(req)
	if err != nil {
		// http.Client errors can contain the complete request URL.
		return netip.Addr{}, errors.New("HTTP request failed or timed out")
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return netip.Addr{}, fmt.Errorf("HTTP status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseSize+1))
	if err != nil {
		return netip.Addr{}, errors.New("cannot read response body")
	}
	if len(body) > maxResponseSize {
		return netip.Addr{}, errors.New("response exceeds 1 MiB")
	}
	return extractIPv4(body)
}
