package security

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"
)

const (
	defaultMaxBodyBytes = 10 << 20
	defaultMaxRedirects = 5
	defaultFetchTimeout = 30 * time.Second
)

type NetPolicy struct {
	AllowPrivate bool
	AllowFakeIP  bool // Only for DNS answers after validating an update URL.
	Timeout      time.Duration
	LookupFunc   func(ctx context.Context, host string) ([]net.IP, error)
}

type FetchLimits struct {
	AllowPrivate bool
	MaxBodyBytes int64
	MaxRedirects int
	Timeout      time.Duration
	LookupFunc   func(ctx context.Context, host string) ([]net.IP, error)
}

var blockedHostnames = map[string]bool{
	"localhost":                true,
	"localhost.localdomain":    true,
	"ip6-localhost":            true,
	"ip6-loopback":             true,
	"metadata.google.internal": true,
	"metadata.goog":            true,
	"metadata":                 true,
}

var blockedHostnameSuffixes = []string{
	".localhost",
	".local",
	".localdomain",
	".internal",
}

func IsBlockedHostname(host string) bool {
	h := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
	if h == "" {
		return true
	}
	if blockedHostnames[h] {
		return true
	}
	for _, sfx := range blockedHostnameSuffixes {
		if strings.HasSuffix(h, sfx) {
			return true
		}
	}
	return false
}

var (
	fakeIPv4Prefix                = netip.MustParsePrefix("198.18.0.0/15")
	fakeIPv6Prefix                = netip.MustParsePrefix("2001:2::/48")
	privateOrReservedIPv4Prefixes = []netip.Prefix{
		netip.MustParsePrefix("0.0.0.0/8"),
		netip.MustParsePrefix("10.0.0.0/8"),
		netip.MustParsePrefix("100.64.0.0/10"),
		netip.MustParsePrefix("127.0.0.0/8"),
		netip.MustParsePrefix("169.254.0.0/16"),
		netip.MustParsePrefix("172.16.0.0/12"),
		netip.MustParsePrefix("192.0.0.0/24"),
		netip.MustParsePrefix("192.0.2.0/24"),
		netip.MustParsePrefix("192.88.99.0/24"),
		netip.MustParsePrefix("192.168.0.0/16"),
		fakeIPv4Prefix,
		netip.MustParsePrefix("198.51.100.0/24"),
		netip.MustParsePrefix("203.0.113.0/24"),
		netip.MustParsePrefix("224.0.0.0/3"),
	}

	ipv4MappedPrefix     = netip.MustParsePrefix("::ffff:0:0/96")
	ipv4TranslatedPrefix = netip.MustParsePrefix("::ffff:0:0:0/96")
	nat64WellKnownPrefix = netip.MustParsePrefix("64:ff9b::/96")
	sixToFourPrefix      = netip.MustParsePrefix("2002::/16")

	privateOrReservedIPv6Prefixes = []netip.Prefix{
		netip.MustParsePrefix("0000::/8"),
		netip.MustParsePrefix("64:ff9b:1::/48"),
		netip.MustParsePrefix("100::/64"),
		netip.MustParsePrefix("2001::/32"),
		fakeIPv6Prefix,
		netip.MustParsePrefix("2001:10::/28"),
		netip.MustParsePrefix("2001:20::/28"),
		netip.MustParsePrefix("2001:db8::/32"),
		netip.MustParsePrefix("fc00::/7"),
		netip.MustParsePrefix("fe00::/8"),
		netip.MustParsePrefix("ff00::/8"),
	}
)

func isPrivateOrReservedIPv4Bytes(b []byte) bool {
	if len(b) != 4 {
		return true
	}
	addr := netip.AddrFrom4([4]byte(b))
	for _, prefix := range privateOrReservedIPv4Prefixes {
		if prefix.Contains(addr) {
			return true
		}
	}
	return false
}

func IsPrivateOrReservedIP(ip net.IP) bool {
	if ip == nil {
		return true
	}
	if v4 := ip.To4(); v4 != nil {
		return isPrivateOrReservedIPv4Bytes(v4)
	}
	v6 := ip.To16()
	if v6 == nil {
		return true
	}
	addr, ok := netip.AddrFromSlice(v6)
	if !ok {
		return true
	}
	if ipv4MappedPrefix.Contains(addr) || ipv4TranslatedPrefix.Contains(addr) || nat64WellKnownPrefix.Contains(addr) {
		return isPrivateOrReservedIPv4Bytes(v6[12:16])
	}
	if sixToFourPrefix.Contains(addr) && isPrivateOrReservedIPv4Bytes(v6[2:6]) {
		return true
	}
	for _, prefix := range privateOrReservedIPv6Prefixes {
		if prefix.Contains(addr) {
			return true
		}
	}
	return false
}

func defaultLookup(ctx context.Context, host string) ([]net.IP, error) {
	addrs, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return nil, err
	}
	ips := make([]net.IP, 0, len(addrs))
	for _, a := range addrs {
		if a.IP != nil {
			ips = append(ips, a.IP)
		}
	}
	return ips, nil
}

func validateFetchTargetWithLookup(ctx context.Context, rawURL string, allowPrivate bool, lookup func(context.Context, string) ([]net.IP, error)) (*url.URL, []net.IP, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, nil, fmt.Errorf("invalid URL: %w", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, nil, fmt.Errorf("blocked URL protocol %q: only http and https are allowed", u.Scheme)
	}
	host := u.Hostname()
	if host == "" {
		return nil, nil, fmt.Errorf("invalid URL hostname in %q", rawURL)
	}

	bareHost := host
	if z := strings.IndexByte(bareHost, '%'); z != -1 {
		bareHost = bareHost[:z]
	}
	if ip := net.ParseIP(bareHost); ip != nil {
		if !allowPrivate && IsPrivateOrReservedIP(ip) {
			return nil, nil, fmt.Errorf("blocked SSRF target IP %q", host)
		}
		return u, []net.IP{ip}, nil
	}

	if !allowPrivate && IsBlockedHostname(host) {
		return nil, nil, fmt.Errorf("blocked SSRF target hostname %q", host)
	}

	if lookup == nil {
		lookup = defaultLookup
	}
	ips, err := lookup(ctx, host)
	if err != nil {
		return nil, nil, fmt.Errorf("DNS lookup failed for %q: %w", host, err)
	}
	if len(ips) == 0 {
		return nil, nil, fmt.Errorf("DNS lookup returned no addresses for %q", host)
	}
	for _, ip := range ips {
		if !allowPrivate && IsPrivateOrReservedIP(ip) {
			return nil, nil, fmt.Errorf("blocked SSRF DNS resolution for %q -> %q", host, ip.String())
		}
	}
	return u, ips, nil
}

func Dial(policy NetPolicy) func(ctx context.Context, network, addr string) (net.Conn, error) {
	timeout := policy.Timeout
	if timeout <= 0 {
		timeout = defaultFetchTimeout
	}
	lookup := policy.LookupFunc
	if lookup == nil {
		lookup = defaultLookup
	}
	dialer := &net.Dialer{Timeout: timeout}

	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, err
		}
		bareHost := host
		if z := strings.IndexByte(bareHost, '%'); z != -1 {
			bareHost = bareHost[:z]
		}
		if ip := net.ParseIP(bareHost); ip != nil {
			if !policy.AllowPrivate && IsPrivateOrReservedIP(ip) {
				return nil, fmt.Errorf("blocked SSRF target IP %q", host)
			}
			return dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
		}

		if !policy.AllowPrivate && IsBlockedHostname(host) {
			return nil, fmt.Errorf("blocked SSRF target hostname %q", host)
		}

		ips, err := lookup(ctx, host)
		if err != nil {
			return nil, fmt.Errorf("DNS lookup failed for %q: %w", host, err)
		}
		if len(ips) == 0 {
			return nil, fmt.Errorf("DNS lookup returned no addresses for %q", host)
		}
		for _, ip := range ips {
			if !policy.AllowPrivate && IsPrivateOrReservedIP(ip) {
				addr, ok := netip.AddrFromSlice(ip)
				unmapped := addr.Unmap()
				if policy.AllowFakeIP && ok && (fakeIPv4Prefix.Contains(unmapped) || fakeIPv6Prefix.Contains(unmapped)) {
					continue
				}
				return nil, fmt.Errorf("blocked SSRF DNS resolution for %q -> %q", host, ip.String())
			}
		}

		var lastErr error
		for _, ip := range ips {
			conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
			if err == nil {
				return conn, nil
			}
			lastErr = err
		}
		if lastErr != nil {
			return nil, lastErr
		}
		return nil, errors.New("no dialable IP addresses")
	}
}

func FetchText(ctx context.Context, rawURL string, lim FetchLimits) (string, error) {
	maxBody := lim.MaxBodyBytes
	if maxBody <= 0 {
		maxBody = defaultMaxBodyBytes
	}
	maxRedir := lim.MaxRedirects
	if maxRedir <= 0 {
		maxRedir = defaultMaxRedirects
	}
	timeout := lim.Timeout
	if timeout <= 0 {
		timeout = defaultFetchTimeout
	}

	if _, _, err := validateFetchTargetWithLookup(ctx, rawURL, lim.AllowPrivate, lim.LookupFunc); err != nil {
		return "", err
	}

	transport := &http.Transport{
		DialContext: Dial(NetPolicy{
			AllowPrivate: lim.AllowPrivate,
			Timeout:      timeout,
			LookupFunc:   lim.LookupFunc,
		}),
	}
	defer transport.CloseIdleConnections()

	client := &http.Client{
		Transport: transport,
		Timeout:   timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) > maxRedir {
				return fmt.Errorf("stopped after %d redirects", maxRedir)
			}
			_, _, err := validateFetchTargetWithLookup(req.Context(), req.URL.String(), lim.AllowPrivate, lim.LookupFunc)
			return err
		},
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", err
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("HTTP %d %s", resp.StatusCode, resp.Status)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil {
		return "", err
	}
	if int64(len(body)) > maxBody {
		return "", fmt.Errorf("response body exceeds %d bytes", maxBody)
	}
	return string(body), nil
}
