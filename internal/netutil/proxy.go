package netutil

import (
	"crypto/tls"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/netproxy"
)

// ProxyMode controls how outbound HTTP requests route through a proxy.
type ProxyMode string

const (
	// ProxySystem uses OS proxy settings (Windows WinHTTP / PAC / WPAD, Android, macOS, Linux)
	// and honors HTTP_PROXY / HTTPS_PROXY environment variables via mygo/netproxy.
	ProxySystem ProxyMode = "system"
	// ProxyCustom routes all non-loopback traffic through a user-specified HTTP(S) or SOCKS5 URL.
	ProxyCustom ProxyMode = "custom"
	// ProxyDirect bypasses all system and environment proxies.
	ProxyDirect ProxyMode = "direct"
)

// DisplayLabel returns the Chinese UI label for a ProxyMode.
func (m ProxyMode) DisplayLabel() string {
	switch m {
	case ProxyCustom:
		return "自定义代理 (HTTP/SOCKS5)"
	case ProxyDirect:
		return "直连（不使用代理）"
	default:
		return "自动检测系统代理"
	}
}

// ModeFromLabel converts a UI dropdown label back into a ProxyMode.
func ModeFromLabel(label string) ProxyMode {
	switch {
	case strings.Contains(label, "自定义"):
		return ProxyCustom
	case strings.Contains(label, "直连"):
		return ProxyDirect
	default:
		return ProxySystem
	}
}

// NormalizeProxyURL validates and normalizes a user-entered proxy URL (defaulting to http:// if scheme is omitted).
func NormalizeProxyURL(raw string) (*url.URL, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil, fmt.Errorf("代理地址不能为空")
	}
	if !strings.Contains(s, "://") {
		s = "http://" + s
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		return nil, fmt.Errorf("无效的代理地址: %s", raw)
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https", "socks5", "socks5h":
		return u, nil
	default:
		return nil, fmt.Errorf("不支持的代理协议 %q（仅支持 http / https / socks5）", u.Scheme)
	}
}

// ProxyRouter provides a thread-safe, hot-swappable http.Transport proxy function
// shared across API resolution, thumbnail fetching, and media downloads.
type ProxyRouter struct {
	mu          sync.RWMutex
	mode        ProxyMode
	customURL   *url.URL
	customRaw   string
	transports  []*http.Transport
	systemProxy func(*http.Request) (*url.URL, error)
}

// NewProxyRouter creates a ProxyRouter initialized to ProxySystem (Windows WinHTTP / OS proxy).
func NewProxyRouter(mode ProxyMode, customRaw string) *ProxyRouter {
	r := &ProxyRouter{
		mode:        ProxySystem,
		systemProxy: netproxy.Proxy,
	}
	_ = r.Configure(mode, customRaw)
	return r
}

// Configure updates the active proxy mode and optional custom URL, closing idle connections
// on all registered transports so subsequent requests immediately use the new route.
func (r *ProxyRouter) Configure(mode ProxyMode, customRaw string) error {
	var parsed *url.URL
	if mode == ProxyCustom {
		u, err := NormalizeProxyURL(customRaw)
		if err != nil {
			return err
		}
		parsed = u
	} else if mode != ProxyDirect {
		mode = ProxySystem
	}

	r.mu.Lock()
	r.mode = mode
	r.customURL = parsed
	r.customRaw = strings.TrimSpace(customRaw)
	transports := append([]*http.Transport(nil), r.transports...)
	r.mu.Unlock()

	for _, tr := range transports {
		tr.CloseIdleConnections()
	}
	return nil
}

// Settings returns the current proxy mode and raw custom URL.
func (r *ProxyRouter) Settings() (ProxyMode, string) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.mode, r.customRaw
}

// ProxyForRequest implements http.Transport.Proxy.
func (r *ProxyRouter) ProxyForRequest(req *http.Request) (*url.URL, error) {
	if req != nil && req.URL != nil && isLoopbackHost(req.URL.Hostname()) {
		return nil, nil
	}

	r.mu.RLock()
	mode := r.mode
	custom := r.customURL
	sysFn := r.systemProxy
	r.mu.RUnlock()

	switch mode {
	case ProxyDirect:
		return nil, nil
	case ProxyCustom:
		return custom, nil
	default:
		if sysFn != nil {
			return sysFn(req)
		}
		return http.ProxyFromEnvironment(req)
	}
}

// ActiveSummary returns a short human-readable description of the active proxy route for targetURL.
func (r *ProxyRouter) ActiveSummary(targetURL string) string {
	r.mu.RLock()
	mode := r.mode
	custom := r.customURL
	r.mu.RUnlock()

	switch mode {
	case ProxyDirect:
		return "直连"
	case ProxyCustom:
		if custom != nil {
			return "代理 " + custom.Host
		}
		return "自定义代理"
	default:
		if u, err := url.Parse(targetURL); err == nil {
			req := &http.Request{URL: u}
			if p, perr := r.ProxyForRequest(req); perr == nil && p != nil {
				return "系统代理 " + p.Host
			}
		}
		return "系统代理（直连）"
	}
}

// NewHTTPClient creates an *http.Client backed by a cloned transport wired to this ProxyRouter.
// Pass timeout == 0 for streaming media downloads whose lifecycle is controlled by context.
func (r *ProxyRouter) NewHTTPClient(timeout time.Duration) *http.Client {
	tr := &http.Transport{
		Proxy:                 r.ProxyForRequest,
		DialContext:           (&net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          32,
		MaxIdleConnsPerHost:   8,
		IdleConnTimeout:       60 * time.Second,
		TLSHandshakeTimeout:   15 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
	}

	r.mu.Lock()
	r.transports = append(r.transports, tr)
	r.mu.Unlock()

	return &http.Client{
		Transport: tr,
		Timeout:   timeout,
	}
}

// NewHLSHTTPClient creates an *http.Client dedicated to concurrent HLS (.m3u8/.ts/.m4s)
// segment downloads. It explicitly disables HTTP/2 multiplexing so each worker uses an
// independent HTTP/1.1 connection (preventing single-connection head-of-line stalls over
// proxies/CDNs), while remaining registered with ProxyRouter for live proxy switching.
func (r *ProxyRouter) NewHLSHTTPClient() *http.Client {
	tr := &http.Transport{
		Proxy: r.ProxyForRequest,
		DialContext: (&net.Dialer{
			Timeout:   10 * time.Second,
			KeepAlive: 15 * time.Second,
		}).DialContext,
		ForceAttemptHTTP2:     false,
		TLSNextProto:          make(map[string]func(authority string, c *tls.Conn) http.RoundTripper),
		MaxIdleConns:          64,
		MaxIdleConnsPerHost:   24,
		MaxConnsPerHost:       24,
		IdleConnTimeout:       30 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 15 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
	}

	r.mu.Lock()
	r.transports = append(r.transports, tr)
	r.mu.Unlock()

	return &http.Client{
		Transport: tr,
		Timeout:   0, // Managed by per-attempt stall watchdog and job context.
	}
}

func isLoopbackHost(host string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	if h == "localhost" || strings.HasSuffix(h, ".localhost") {
		return true
	}
	if ip := net.ParseIP(h); ip != nil {
		return ip.IsLoopback()
	}
	return false
}
