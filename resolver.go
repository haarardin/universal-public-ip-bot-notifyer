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
var sharedAddressSpace = netip.MustParsePrefix("100.64.0.0/10")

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
		},
		providers: providers,
	}
}

func extractIPv4(body []byte) (netip.Addr, error) {
	for _, match := range ipv4Pattern.FindAll(body, -1) {
		ip, err := netip.ParseAddr(string(match))
		if err != nil || !ip.Is4() || !ip.IsGlobalUnicast() ||
			ip.IsPrivate() || sharedAddressSpace.Contains(ip) {
			continue
		}
		return ip, nil
	}
	return netip.Addr{}, errors.New("no usable IPv4 address in response")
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
