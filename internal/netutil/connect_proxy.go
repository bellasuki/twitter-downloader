package netutil

import (
	"bufio"
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"golang.org/x/net/proxy"
)

// WebViewProxyConfig holds an HTTP proxy endpoint formatted for MyGo's SessionProxyConfig
// (always a numeric IP and explicit port) plus an optional cleanup hook for local bridges.
type WebViewProxyConfig struct {
	HTTPProxy string
	Username  string
	Password  string
	Close     func()
}

// ResolveWebViewProxy translates ProxyRouter's active settings into a WebView2-compatible
// HTTP proxy endpoint. System/Direct modes return an empty config so WebView2 follows OS
// settings natively. Custom HTTP(IP) proxies pass through directly; custom SOCKS5 or
// hostname proxies spin up a tiny local 127.0.0.1 HTTP CONNECT bridge.
func (r *ProxyRouter) ResolveWebViewProxy() (WebViewProxyConfig, error) {
	if r == nil {
		return WebViewProxyConfig{}, nil
	}
	mode, raw := r.Settings()
	if mode != ProxyCustom || strings.TrimSpace(raw) == "" {
		return WebViewProxyConfig{}, nil
	}
	u, err := NormalizeProxyURL(raw)
	if err != nil {
		return WebViewProxyConfig{}, err
	}

	var user, pass string
	if u.User != nil {
		user = u.User.Username()
		pass, _ = u.User.Password()
	}

	// Fast path: already an http://<numeric-ip>:<port> proxy that MyGo SessionProxyConfig accepts natively.
	if strings.EqualFold(u.Scheme, "http") && net.ParseIP(u.Hostname()) != nil && u.Port() != "" {
		return WebViewProxyConfig{
			HTTPProxy: "http://" + net.JoinHostPort(u.Hostname(), u.Port()),
			Username:  user,
			Password:  pass,
		}, nil
	}

	// Bridge path: SOCKS5 / hostname custom proxy -> local 127.0.0.1 HTTP CONNECT proxy.
	bridgeURL, stopFn, err := startConnectBridge(u)
	if err != nil {
		return WebViewProxyConfig{}, err
	}
	return WebViewProxyConfig{
		HTTPProxy: bridgeURL,
		Close:     stopFn,
	}, nil
}

func startConnectBridge(upstream *url.URL) (string, func(), error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", nil, fmt.Errorf("启动本地代理桥接失败: %w", err)
	}

	dialUpstream, err := buildUpstreamDialer(upstream)
	if err != nil {
		_ = ln.Close()
		return "", nil, err
	}

	httpClient := &http.Client{
		Transport: &http.Transport{
			Proxy: http.ProxyURL(upstream),
			DialContext: (&net.Dialer{
				Timeout:   15 * time.Second,
				KeepAlive: 30 * time.Second,
			}).DialContext,
		},
	}

	srv := &http.Server{
		ReadHeaderTimeout: 15 * time.Second,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			if req.Method == http.MethodConnect {
				handleTunnel(w, req, dialUpstream)
				return
			}
			handleForwardHTTP(w, req, httpClient)
		}),
	}
	go func() {
		_ = srv.Serve(ln)
	}()

	stop := func() {
		ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
		defer cancel()
		_ = srv.Shutdown(ctx)
		_ = ln.Close()
		httpClient.CloseIdleConnections()
	}
	return "http://" + ln.Addr().String(), stop, nil
}

func buildUpstreamDialer(upstream *url.URL) (func(ctx context.Context, addr string) (net.Conn, error), error) {
	base := &net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}
	scheme := strings.ToLower(upstream.Scheme)
	if scheme == "socks5" || scheme == "socks5h" {
		d, err := proxy.FromURL(upstream, base)
		if err != nil {
			return nil, fmt.Errorf("初始化 SOCKS5 代理失败: %w", err)
		}
		return func(ctx context.Context, addr string) (net.Conn, error) {
			if cd, ok := d.(proxy.ContextDialer); ok {
				return cd.DialContext(ctx, "tcp", addr)
			}
			return d.Dial("tcp", addr)
		}, nil
	}

	// Upstream HTTP proxy: dial proxy host and issue HTTP CONNECT.
	proxyAddr := upstream.Host
	if upstream.Port() == "" {
		proxyAddr = net.JoinHostPort(upstream.Hostname(), "80")
	}
	var authHeader string
	if upstream.User != nil {
		creds := upstream.User.Username() + ":"
		if p, ok := upstream.User.Password(); ok {
			creds += p
		}
		authHeader = "Proxy-Authorization: Basic " + base64.StdEncoding.EncodeToString([]byte(creds)) + "\r\n"
	}

	return func(ctx context.Context, addr string) (net.Conn, error) {
		conn, err := base.DialContext(ctx, "tcp", proxyAddr)
		if err != nil {
			return nil, err
		}
		reqStr := fmt.Sprintf("CONNECT %s HTTP/1.1\r\nHost: %s\r\n%s\r\n", addr, addr, authHeader)
		if _, err := io.WriteString(conn, reqStr); err != nil {
			_ = conn.Close()
			return nil, err
		}
		br := bufio.NewReader(conn)
		resp, err := http.ReadResponse(br, &http.Request{Method: http.MethodConnect})
		if err != nil {
			_ = conn.Close()
			return nil, err
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			_ = conn.Close()
			return nil, fmt.Errorf("upstream proxy CONNECT %s: %s", addr, resp.Status)
		}
		return conn, nil
	}, nil
}

func handleTunnel(w http.ResponseWriter, req *http.Request, dial func(context.Context, string) (net.Conn, error)) {
	dest, err := dial(req.Context(), req.Host)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	hj, ok := w.(http.Hijacker)
	if !ok {
		_ = dest.Close()
		http.Error(w, "hijacking not supported", http.StatusInternalServerError)
		return
	}
	clientConn, _, err := hj.Hijack()
	if err != nil {
		_ = dest.Close()
		return
	}
	_, _ = io.WriteString(clientConn, "HTTP/1.1 200 Connection Established\r\n\r\n")

	go func() {
		defer dest.Close()
		defer clientConn.Close()
		_, _ = io.Copy(dest, clientConn)
	}()
	go func() {
		defer dest.Close()
		defer clientConn.Close()
		_, _ = io.Copy(clientConn, dest)
	}()
}

func handleForwardHTTP(w http.ResponseWriter, req *http.Request, client *http.Client) {
	outReq := req.Clone(req.Context())
	outReq.RequestURI = ""
	resp, err := client.Do(outReq)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()

	for k, vals := range resp.Header {
		for _, v := range vals {
			w.Header().Add(k, v)
		}
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
}
