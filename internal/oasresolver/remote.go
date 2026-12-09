package oasresolver

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Default bounds for fetching an HTTPS source.
const (
	DefaultRemoteMaxSize      int64 = 2 << 20
	DefaultRemoteTimeout            = 5 * time.Second
	DefaultRemoteMaxRedirects       = 2
)

// Sentinel errors returned (wrapped) when a remote source is refused.
var (
	ErrRemoteDisabled   = errors.New("remote source URLs are disabled")
	ErrPlainHTTP        = errors.New("plain HTTP source URLs are not supported")
	ErrTooLarge         = errors.New("remote source exceeds the size limit")
	ErrTimeout          = errors.New("remote source fetch timed out")
	ErrTooManyRedirects = errors.New("remote source exceeds the redirect limit")
	ErrBlockedAddress   = errors.New("remote source resolves to a blocked address")
)

// RemoteOptions controls whether and how HTTPS sources are fetched.
// Remote loading stays off unless Allow is set.
type RemoteOptions struct {
	Allow        bool
	MaxSize      int64
	Timeout      time.Duration
	MaxRedirects int
	// Transport overrides the HTTP transport; nil uses a copy of
	// http.DefaultTransport that refuses blockedIP addresses.
	Transport http.RoundTripper
}

// DefaultRemoteOptions returns remote loading disabled, with the default
// bounds ready for when it is enabled.
func DefaultRemoteOptions() RemoteOptions {
	return RemoteOptions{
		MaxSize:      DefaultRemoteMaxSize,
		Timeout:      DefaultRemoteTimeout,
		MaxRedirects: DefaultRemoteMaxRedirects,
	}
}

// remoteURL reports whether rawURL is an http(s) URL, returning it parsed.
func remoteURL(rawURL string) (*url.URL, bool) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, false
	}
	scheme := strings.ToLower(u.Scheme)
	return u, scheme == "http" || scheme == "https"
}

// fetch downloads an HTTPS source within the bounds of opts.
func fetch(ctx context.Context, u *url.URL, opts RemoteOptions) ([]byte, error) {
	rawURL := u.Redacted()
	if strings.ToLower(u.Scheme) != "https" {
		return nil, plainHTTPError(rawURL)
	}
	if !opts.Allow {
		return nil, fmt.Errorf("%w\n\turl: %s\n\thint: pass --allow-remote to fetch HTTPS sources, or use a local file", ErrRemoteDisabled, rawURL)
	}
	if opts.Timeout <= 0 {
		opts.Timeout = DefaultRemoteTimeout
	}
	if opts.MaxSize <= 0 {
		opts.MaxSize = DefaultRemoteMaxSize
	}
	if opts.Transport == nil {
		opts.Transport = sharedGuardedTransport()
	}
	client := &http.Client{
		Transport: opts.Transport,
		Timeout:   opts.Timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			switch strings.ToLower(req.URL.Scheme) {
			case "https":
			case "http":
				return plainHTTPError(req.URL.Redacted())
			default:
				return fmt.Errorf("redirect to unsupported url scheme %q: %s", req.URL.Scheme, req.URL.Redacted())
			}
			if len(via) > opts.MaxRedirects {
				return fmt.Errorf("%w (%d)\n\thint: raise --remote-max-redirects", ErrTooManyRedirects, opts.MaxRedirects)
			}
			return nil
		},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, fetchError(rawURL, err, opts)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fetchError(rawURL, err, opts)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, fmt.Errorf("fetch %s: unexpected status %s", rawURL, resp.Status)
	}
	if resp.ContentLength > opts.MaxSize {
		return nil, tooLargeError(rawURL, opts)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, min(opts.MaxSize, math.MaxInt64-1)+1))
	if err != nil {
		return nil, fetchError(rawURL, err, opts)
	}
	if int64(len(raw)) > opts.MaxSize {
		return nil, tooLargeError(rawURL, opts)
	}
	return raw, nil
}

// blockedIP reports addresses a source URL must never reach: link-local
// (cloud metadata endpoints such as 169.254.169.254), the AWS IPv6 metadata
// address, unspecified and multicast. Loopback and private networks stay
// reachable because contracts are often served from internal hosts.
func blockedIP(ip netip.Addr) bool {
	ip = ip.Unmap()
	return ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() ||
		ip.IsUnspecified() || ip == awsIPv6Metadata
}

// sharedGuardedTransport lets every fetch reuse one connection pool.
var sharedGuardedTransport = sync.OnceValue(guardedTransport)

var awsIPv6Metadata = netip.MustParseAddr("fd00:ec2::254")

// guardedTransport checks the resolved address at dial time, so neither a
// redirect nor a DNS answer can lead the fetch to a blocked address.
func guardedTransport() http.RoundTripper {
	base, ok := http.DefaultTransport.(*http.Transport)
	if !ok {
		base = &http.Transport{Proxy: http.ProxyFromEnvironment}
	}
	t := base.Clone()
	dialer := &net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second, Control: func(_, address string, _ syscall.RawConn) error {
		ap, err := netip.ParseAddrPort(address)
		if err != nil || blockedIP(ap.Addr()) {
			return fmt.Errorf("%w (%s)", ErrBlockedAddress, address)
		}
		return nil
	}}
	t.DialContext = dialer.DialContext
	return t
}

func fetchError(rawURL string, err error, opts RemoteOptions) error {
	// *url.Error quotes the request URL, credentials included on a redirect.
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		err = urlErr.Err
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return fmt.Errorf("%w after %s\n\turl: %s\n\thint: raise --remote-timeout", ErrTimeout, opts.Timeout, rawURL)
	}
	return fmt.Errorf("fetch %s: %w", rawURL, err)
}

func plainHTTPError(rawURL string) error {
	return fmt.Errorf("%w\n\turl: %s\n\thint: serve the contract over HTTPS, or use a local file", ErrPlainHTTP, rawURL)
}

func tooLargeError(rawURL string, opts RemoteOptions) error {
	return fmt.Errorf("%w (%d bytes)\n\turl: %s\n\thint: raise --remote-max-size", ErrTooLarge, opts.MaxSize, rawURL)
}
