package netutil

import (
	"net/http"
	"net/url"
	"testing"
)

func TestNormalizeProxyURL(t *testing.T) {
	u, err := NormalizeProxyURL("127.0.0.1:7890")
	if err != nil || u.Scheme != "http" || u.Host != "127.0.0.1:7890" {
		t.Fatalf("default scheme failed: u=%v err=%v", u, err)
	}

	u2, err := NormalizeProxyURL("socks5://127.0.0.1:10808")
	if err != nil || u2.Scheme != "socks5" || u2.Host != "127.0.0.1:10808" {
		t.Fatalf("socks5 failed: u=%v err=%v", u2, err)
	}

	if _, err := NormalizeProxyURL("ftp://127.0.0.1:21"); err == nil {
		t.Fatal("expected error for unsupported scheme ftp")
	}
	if _, err := NormalizeProxyURL(""); err == nil {
		t.Fatal("expected error for empty url")
	}
}

func TestProxyRouterModesAndLoopbackBypass(t *testing.T) {
	router := NewProxyRouter(ProxySystem, "")
	router.systemProxy = func(req *http.Request) (*url.URL, error) {
		return url.Parse("http://127.0.0.1:7890")
	}

	extReq, _ := http.NewRequest(http.MethodGet, "https://api.fxtwitter.com/status/1", nil)
	localReq, _ := http.NewRequest(http.MethodGet, "http://127.0.0.1:8080/test", nil)

	// Loopback must always bypass proxy.
	if p, err := router.ProxyForRequest(localReq); err != nil || p != nil {
		t.Fatalf("loopback should bypass proxy, got p=%v err=%v", p, err)
	}

	// System mode delegates to OS proxy resolver.
	p, err := router.ProxyForRequest(extReq)
	if err != nil || p == nil || p.Host != "127.0.0.1:7890" {
		t.Fatalf("system mode proxy = %v, err = %v", p, err)
	}

	// Custom SOCKS5 mode overrides system proxy.
	if err := router.Configure(ProxyCustom, "socks5://127.0.0.1:10808"); err != nil {
		t.Fatalf("Configure custom failed: %v", err)
	}
	p, err = router.ProxyForRequest(extReq)
	if err != nil || p == nil || p.Scheme != "socks5" || p.Host != "127.0.0.1:10808" {
		t.Fatalf("custom mode proxy = %v, err = %v", p, err)
	}

	// Direct mode disables proxy entirely.
	if err := router.Configure(ProxyDirect, ""); err != nil {
		t.Fatalf("Configure direct failed: %v", err)
	}
	if p, err := router.ProxyForRequest(extReq); err != nil || p != nil {
		t.Fatalf("direct mode should return nil proxy, got p=%v err=%v", p, err)
	}
}

func TestNewHLSHTTPClientDisablesHTTP2AndHonorsProxyRouter(t *testing.T) {
	router := NewProxyRouter(ProxyCustom, "http://127.0.0.1:7890")
	client := router.NewHLSHTTPClient()
	if client == nil {
		t.Fatal("NewHLSHTTPClient returned nil")
	}
	if client.Timeout != 0 {
		t.Fatalf("expected client.Timeout == 0 for streaming watchdog control, got %v", client.Timeout)
	}
	tr, ok := client.Transport.(*http.Transport)
	if !ok || tr == nil {
		t.Fatalf("expected *http.Transport, got %T", client.Transport)
	}
	if tr.ForceAttemptHTTP2 {
		t.Fatal("expected ForceAttemptHTTP2 == false for HLS transport")
	}
	if tr.TLSNextProto == nil || len(tr.TLSNextProto) != 0 {
		t.Fatalf("expected non-nil empty TLSNextProto map to force HTTP/1.1, got %v", tr.TLSNextProto)
	}
	if tr.MaxIdleConnsPerHost < 16 || tr.MaxConnsPerHost < 16 {
		t.Fatalf("expected high per-host connection pool for concurrent HLS workers, got idle=%d max=%d", tr.MaxIdleConnsPerHost, tr.MaxConnsPerHost)
	}
	if tr.ResponseHeaderTimeout <= 0 {
		t.Fatal("expected positive ResponseHeaderTimeout on HLS transport")
	}

	req, _ := http.NewRequest(http.MethodGet, "https://prod-fastly-p.video.pscp.tv/chunk_00001.ts", nil)
	p, err := tr.Proxy(req)
	if err != nil || p == nil || p.Host != "127.0.0.1:7890" {
		t.Fatalf("expected custom proxy on HLS transport, got p=%v err=%v", p, err)
	}
	if err := router.Configure(ProxyDirect, ""); err != nil {
		t.Fatal(err)
	}
	p, err = tr.Proxy(req)
	if err != nil || p != nil {
		t.Fatalf("expected hot-switched direct mode on HLS transport, got p=%v err=%v", p, err)
	}
}
