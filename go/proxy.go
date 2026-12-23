package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

const (
	maxProxyTransports     = 128
	maxProxyResponseBytes  = 64 << 20
	proxyBufferedTimeout   = 20 * time.Minute
	localProxyStreamPrefix = "wb-proxy-stream-"
)

// proxyRoute is one credential's explicit network route. enabled=false leaves
// requests on the host's HTTP bridge so CPA keeps its request logging and global
// proxy policy for accounts without a per-credential proxy_url.
type proxyRoute struct {
	enabled bool
	direct  bool
	url     *url.URL
	key     string
}

// resolveProxyRoute gives mutable host metadata precedence over the persisted
// credential field, matching how CPA's other executors read proxy_url.
func resolveProxyRoute(storageJSON []byte, metadata map[string]any) (proxyRoute, error) {
	var stored struct {
		ProxyURL string `json:"proxy_url"`
	}
	_ = json.Unmarshal(storageJSON, &stored)
	raw := strings.TrimSpace(stored.ProxyURL)
	if metadata != nil {
		if value, ok := metadata["proxy_url"]; ok {
			if text, ok := value.(string); ok {
				raw = strings.TrimSpace(text)
			}
		}
	}
	return parseProxyRoute(raw)
}

// parseProxyRoute accepts http, https, socks5, socks5h (scheme optional, HTTP
// implied) plus explicit direct/none. Invalid routes fail closed so a typo never
// silently sends a bound account from a datacenter IP. Errors never echo the raw
// URL, which may carry proxy credentials.
func parseProxyRoute(raw string) (proxyRoute, error) {
	raw = strings.TrimSpace(raw)
	switch strings.ToLower(raw) {
	case "":
		return proxyRoute{}, nil
	case "direct", "none":
		return proxyRoute{enabled: true, direct: true, key: "direct"}, nil
	}
	if !strings.Contains(raw, "://") {
		raw = "http://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		return proxyRoute{}, errors.New("invalid WorkBuddy proxy_url")
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https", "socks5", "socks5h":
	default:
		return proxyRoute{}, errors.New("unsupported WorkBuddy proxy_url scheme")
	}
	u.Scheme = strings.ToLower(u.Scheme)
	u.Fragment = ""
	return proxyRoute{enabled: true, url: u, key: u.String()}, nil
}

// proxyTransportFactory is a test seam; production builds a standard transport.
var proxyTransportFactory = defaultProxyTransport

func defaultProxyTransport(route proxyRoute) http.RoundTripper {
	dialer := &net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}
	transport := &http.Transport{
		DialContext:           dialer.DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          64,
		MaxIdleConnsPerHost:   8,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   15 * time.Second,
		ExpectContinueTimeout: time.Second,
	}
	if !route.direct && route.url != nil {
		transport.Proxy = http.ProxyURL(route.url)
	}
	return transport
}

var proxyTransportCache = struct {
	sync.Mutex
	entries map[string]http.RoundTripper
	order   []string
}{entries: map[string]http.RoundTripper{}}

func proxyTransportFor(route proxyRoute) http.RoundTripper {
	proxyTransportCache.Lock()
	defer proxyTransportCache.Unlock()
	if rt, ok := proxyTransportCache.entries[route.key]; ok {
		return rt
	}
	rt := proxyTransportFactory(route)
	if rt == nil {
		rt = defaultProxyTransport(route)
	}
	if len(proxyTransportCache.order) >= maxProxyTransports {
		oldest := proxyTransportCache.order[0]
		proxyTransportCache.order = proxyTransportCache.order[1:]
		if previous, ok := proxyTransportCache.entries[oldest]; ok {
			delete(proxyTransportCache.entries, oldest)
			closeIdleRoundTripper(previous)
		}
	}
	proxyTransportCache.entries[route.key] = rt
	proxyTransportCache.order = append(proxyTransportCache.order, route.key)
	return rt
}

func closeIdleRoundTripper(rt http.RoundTripper) {
	if closer, ok := rt.(interface{ CloseIdleConnections() }); ok {
		closer.CloseIdleConnections()
	}
}

func resetProxyTransports() {
	proxyTransportCache.Lock()
	entries := proxyTransportCache.entries
	proxyTransportCache.entries = map[string]http.RoundTripper{}
	proxyTransportCache.order = nil
	proxyTransportCache.Unlock()
	for _, rt := range entries {
		closeIdleRoundTripper(rt)
	}
}

// closeAllLocalProxyStreams shuts down proxied streams still open at plugin unload.
func closeAllLocalProxyStreams() {
	localProxyStreams.Lock()
	all := make([]*localProxyStream, 0, len(localProxyStreams.items))
	for id, item := range localProxyStreams.items {
		all = append(all, item)
		delete(localProxyStreams.items, id)
	}
	localProxyStreams.Unlock()
	for _, item := range all {
		item.close()
	}
}

func proxyHTTPClient(route proxyRoute, timeout time.Duration) *http.Client {
	return &http.Client{Transport: proxyTransportFor(route), Timeout: timeout}
}

type proxySender struct {
	route proxyRoute
	ctx   context.Context
}

func senderForProxy(base httpSender, route proxyRoute) httpSender {
	if !route.enabled {
		return base
	}
	return proxySender{route: route}
}

func (s proxySender) Do(req pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error) {
	ctx := s.ctx
	if ctx == nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.Background(), proxyBufferedTimeout)
		defer cancel()
	}
	var body io.Reader
	if len(req.Body) > 0 {
		body = bytes.NewReader(req.Body)
	}
	httpReq, err := http.NewRequestWithContext(ctx, req.Method, req.URL, body)
	if err != nil {
		return pluginapi.HTTPResponse{}, pluginabi.NewError("invalid_request", "invalid WorkBuddy proxy request", 400)
	}
	for key, values := range req.Headers {
		for _, value := range values {
			httpReq.Header.Add(key, value)
		}
	}
	resp, err := proxyHTTPClient(s.route, 0).Do(httpReq)
	if err != nil {
		return pluginapi.HTTPResponse{}, proxyTransportFailure(err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxProxyResponseBytes+1))
	if err != nil {
		return pluginapi.HTTPResponse{}, pluginabi.NewError(pluginabi.ErrorCodeStreamTruncated,
			"WorkBuddy proxied response stream ended before completion", http.StatusBadGateway)
	}
	if len(raw) > maxProxyResponseBytes {
		return pluginapi.HTTPResponse{}, pluginabi.NewError("response_too_large", "WorkBuddy response exceeded the size limit", http.StatusBadGateway)
	}
	return pluginapi.HTTPResponse{StatusCode: resp.StatusCode, Headers: resp.Header.Clone(), Body: raw}, nil
}

// proxyTransportFailure keeps proxy/dial failures off the credential's health
// record: a broken proxy is an egress fault, not an account fault.
func proxyTransportFailure(err error) error {
	var detail *pluginabi.Error
	if errors.As(err, &detail) {
		return detail
	}
	text := strings.ToLower(err.Error())
	if strings.Contains(text, "context canceled") || strings.Contains(text, "client closed") {
		return transportFailure(err)
	}
	status := http.StatusBadGateway
	if strings.Contains(text, "deadline exceeded") || strings.Contains(text, "timeout") || strings.Contains(text, "timed out") {
		status = http.StatusGatewayTimeout
	}
	return pluginabi.NewError(pluginabi.ErrorCodeTransientTransport,
		"WorkBuddy upstream could not be reached through the credential's network route", status)
}

type localProxyStream struct {
	body      io.ReadCloser
	cancel    context.CancelFunc
	closeOnce sync.Once
	mu        sync.Mutex
	closed    bool
}

func (s *localProxyStream) close() {
	s.closeOnce.Do(func() {
		s.mu.Lock()
		s.closed = true
		s.mu.Unlock()
		s.cancel()
		_ = s.body.Close()
	})
}

func (s *localProxyStream) isClosed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closed
}

var localProxyStreams = struct {
	sync.Mutex
	items map[string]*localProxyStream
}{items: map[string]*localProxyStream{}}

// openProxyStream opens the upstream chat body through the credential's proxy
// transport and exposes it behind the same stream-read/close seams the stream
// pump uses for host HTTP streams.
func openProxyStream(plan requestPlan) (hostStreamResponse, error) {
	var body io.Reader
	if len(plan.HTTP.Body) > 0 {
		body = bytes.NewReader(plan.HTTP.Body)
	}
	ctx, cancel := context.WithCancel(context.Background())
	req, err := http.NewRequestWithContext(ctx, plan.HTTP.Method, plan.HTTP.URL, body)
	if err != nil {
		cancel()
		return hostStreamResponse{}, errors.New("invalid WorkBuddy proxy request")
	}
	for key, values := range plan.HTTP.Headers {
		for _, value := range values {
			req.Header.Add(key, value)
		}
	}
	resp, err := proxyHTTPClient(plan.proxy, 0).Do(req)
	if err != nil {
		cancel()
		return hostStreamResponse{}, proxyTransportFailure(err)
	}
	id := localProxyStreamPrefix + randomID()
	localProxyStreams.Lock()
	localProxyStreams.items[id] = &localProxyStream{body: resp.Body, cancel: cancel}
	localProxyStreams.Unlock()
	return hostStreamResponse{
		StatusCode: resp.StatusCode,
		Headers:    resp.Header.Clone(),
		StreamID:   id,
	}, nil
}

func readLocalProxyStream(id string) (hostReadResponse, error) {
	localProxyStreams.Lock()
	item := localProxyStreams.items[id]
	localProxyStreams.Unlock()
	if item == nil {
		return hostReadResponse{Done: true}, nil
	}
	buf := make([]byte, 32*1024)
	n, err := item.body.Read(buf)
	out := hostReadResponse{}
	if n > 0 {
		out.Payload = append([]byte(nil), buf[:n]...)
	}
	if err == nil {
		return out, nil
	}
	if errors.Is(err, io.EOF) || item.isClosed() {
		out.Done = true
		return out, nil
	}
	return out, pluginabi.NewError(pluginabi.ErrorCodeStreamTruncated,
		"WorkBuddy proxied stream interrupted before completion", http.StatusBadGateway)
}

func closeLocalProxyStream(id string) {
	localProxyStreams.Lock()
	item := localProxyStreams.items[id]
	delete(localProxyStreams.items, id)
	localProxyStreams.Unlock()
	if item != nil {
		item.close()
	}
}
