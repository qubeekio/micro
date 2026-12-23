package media

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/qubeekio/micro/internal/core"
)

const fetchTimeout = 15 * time.Second

var nonPublicPrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("2001:db8::/32"),
}

func isPublicIP(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsValid() || ip.Zone() != "" {
		return false
	}
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() {
		return false
	}
	for _, prefix := range nonPublicPrefixes {
		if prefix.Contains(ip) {
			return false
		}
	}
	return true
}

func parsePublicHTTPSURL(raw string) (*url.URL, string, string, error) {
	if raw == "" || strings.ContainsAny(raw, " \t\r\n\\#") {
		return nil, "", "", core.ErrInvalid
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Opaque != "" {
		return nil, "", "", core.ErrInvalid
	}
	host := u.Hostname()
	if host == "" || strings.Contains(host, "%") {
		return nil, "", "", core.ErrInvalid
	}
	port := u.Port()
	if port == "" {
		port = "443"
	} else if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
		return nil, "", "", core.ErrInvalid
	}
	return u, host, port, nil
}

func fetchPublicImage(ctx context.Context, rawURL string) ([]byte, error) {
	u, host, port, err := parsePublicHTTPSURL(rawURL)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, fetchTimeout)
	defer cancel()
	var target netip.Addr
	if parsed, err := netip.ParseAddr(host); err == nil {
		if !isPublicIP(parsed) {
			return nil, core.ErrInvalid
		}
		target = parsed.Unmap()
	} else {
		addrs, err := net.DefaultResolver.LookupIPAddr(ctx, host)
		if err != nil || len(addrs) == 0 {
			return nil, core.ErrUnavailable
		}
		for _, candidate := range addrs {
			addr, ok := netip.AddrFromSlice(candidate.IP)
			if !ok || !isPublicIP(addr) {
				return nil, core.ErrInvalid
			}
			if !target.IsValid() {
				target = addr.Unmap()
			}
		}
	}
	// Dial the validated literal IP directly to prevent DNS rebinding.
	dialAddr := net.JoinHostPort(target.String(), port)
	dialer := &net.Dialer{Timeout: 5 * time.Second}
	transport := &http.Transport{
		Proxy:             nil,
		DisableKeepAlives: true,
		DialContext: func(dctx context.Context, network, _ string) (net.Conn, error) {
			return dialer.DialContext(dctx, network, dialAddr)
		},
		TLSHandshakeTimeout:   5 * time.Second,
		ResponseHeaderTimeout: 10 * time.Second,
	}
	defer transport.CloseIdleConnections()
	client := &http.Client{
		Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, core.ErrInvalid
	}
	req.Header.Set("Accept", "image/jpeg, image/png")
	resp, err := client.Do(req)
	if err != nil {
		return nil, core.ErrUnavailable
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.ContentLength > maxBytes {
		return nil, core.ErrInvalid
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, core.ErrUnavailable
	}
	if len(data) == 0 || len(data) > maxBytes {
		return nil, core.ErrInvalid
	}
	return data, nil
}
