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
