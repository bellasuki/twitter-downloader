package netutil

import (
	"strings"
	"testing"
)

func TestResolveWebViewProxyModes(t *testing.T) {
	// System mode returns empty so WebView2 uses OS proxy natively.
	r := NewProxyRouter(ProxySystem, "")
	cfg, err := r.ResolveWebViewProxy()
	if err != nil {
		t.Fatalf("ResolveWebViewProxy system failed: %v", err)
	}
	if cfg.HTTPProxy != "" || cfg.Close != nil {
		t.Fatalf("expected empty WebView proxy in system mode, got %+v", cfg)
	}

	// Custom HTTP with numeric IP passes straight through without starting a bridge.
	if err := r.Configure(ProxyCustom, "http://user:pass@127.0.0.1:7890"); err != nil {
		t.Fatal(err)
	}
	cfg, err = r.ResolveWebViewProxy()
	if err != nil {
		t.Fatalf("ResolveWebViewProxy custom HTTP failed: %v", err)
	}
	if cfg.HTTPProxy != "http://127.0.0.1:7890" || cfg.Username != "user" || cfg.Password != "pass" || cfg.Close != nil {
		t.Fatalf("unexpected direct HTTP WebView proxy: %+v", cfg)
	}

	// Custom SOCKS5 spins up a local 127.0.0.1 HTTP CONNECT bridge cleanly.
	if err := r.Configure(ProxyCustom, "socks5://127.0.0.1:10808"); err != nil {
		t.Fatal(err)
	}
	cfg, err = r.ResolveWebViewProxy()
	if err != nil {
		t.Fatalf("ResolveWebViewProxy custom SOCKS5 failed: %v", err)
	}
	if cfg.Close == nil || !strings.HasPrefix(cfg.HTTPProxy, "http://127.0.0.1:") {
		t.Fatalf("expected local bridge URL for SOCKS5, got %+v", cfg)
	}
	cfg.Close()
}
