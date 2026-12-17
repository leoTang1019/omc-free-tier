package opencodezen

import (
	"bufio"
	"bytes"
	"context"
	stdtls "crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	utls "github.com/bogdanfinn/utls"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
	xproxy "golang.org/x/net/proxy"
)

const (
	directResponseLimit = 64 << 20
	directReadChunk     = 32 << 10
	directDialTimeout   = 20 * time.Second
	directHeaderTimeout = 120 * time.Second
	directStreamPrefix  = "direct-"
)

// Zen's free gateway only accepts free-model chat requests that arrive with
// Bun's TLS ClientHello and HTTP/1.1 ALPN. A normal Go TLS handshake gets 429
// FreeUsageLimitError even when every HTTP header and body field matches an
// OpenCode client. Model discovery and version checks do not need this wire
// shape, so they continue through the plugin host.
func bunClientHello() utls.ClientHelloID {
	return utls.ClientHelloID{
		Client:  "Bun",
		Version: "1",
		SpecFactory: func() (utls.ClientHelloSpec, error) {
			return utls.ClientHelloSpec{
				CipherSuites: []uint16{
					utls.TLS_AES_128_GCM_SHA256,
					utls.TLS_AES_256_GCM_SHA384,
					utls.TLS_CHACHA20_POLY1305_SHA256,
					utls.TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256,
					utls.TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256,
					utls.TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384,
					utls.TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384,
					utls.TLS_ECDHE_ECDSA_WITH_CHACHA20_POLY1305_SHA256,
					utls.TLS_ECDHE_RSA_WITH_CHACHA20_POLY1305_SHA256,
					utls.TLS_ECDHE_ECDSA_WITH_AES_128_CBC_SHA,
					utls.TLS_ECDHE_RSA_WITH_AES_128_CBC_SHA,
					utls.TLS_ECDHE_ECDSA_WITH_AES_256_CBC_SHA,
					utls.TLS_ECDHE_RSA_WITH_AES_256_CBC_SHA,
					utls.TLS_RSA_WITH_AES_128_GCM_SHA256,
					utls.TLS_RSA_WITH_AES_256_GCM_SHA384,
					utls.TLS_RSA_WITH_AES_128_CBC_SHA,
					utls.TLS_RSA_WITH_AES_256_CBC_SHA,
				},
				CompressionMethods: []uint8{utls.CompressionNone},
				Extensions: []utls.TLSExtension{
					&utls.SNIExtension{},
					&utls.ExtendedMasterSecretExtension{},
					&utls.RenegotiationInfoExtension{Renegotiation: utls.RenegotiateOnceAsClient},
					&utls.SupportedCurvesExtension{Curves: []utls.CurveID{
						utls.X25519MLKEM768,
						utls.X25519,
						utls.CurveP256,
						utls.CurveP384,
					}},
					&utls.SupportedPointsExtension{SupportedPoints: []byte{utls.PointFormatUncompressed}},
					&utls.SessionTicketExtension{},
					&utls.ALPNExtension{AlpnProtocols: []string{"http/1.1"}},
					&utls.StatusRequestExtension{},
					&utls.SignatureAlgorithmsExtension{SupportedSignatureAlgorithms: []utls.SignatureScheme{
						utls.ECDSAWithP256AndSHA256,
						utls.PSSWithSHA256,
						utls.PKCS1WithSHA256,
						utls.ECDSAWithP384AndSHA384,
						utls.PSSWithSHA384,
						utls.PKCS1WithSHA384,
						utls.PSSWithSHA512,
						utls.PKCS1WithSHA512,
						utls.Ed25519,
						utls.ECDSAWithP521AndSHA512,
						utls.PKCS1WithSHA1,
					}},
					&utls.SCTExtension{},
					&utls.KeyShareExtension{KeyShares: []utls.KeyShare{
						{Group: utls.X25519MLKEM768},
						{Group: utls.X25519},
					}},
					&utls.PSKKeyExchangeModesExtension{Modes: []uint8{utls.PskModeDHE}},
					&utls.SupportedVersionsExtension{Versions: []uint16{
						utls.VersionTLS13,
						utls.VersionTLS12,
					}},
				},
				TLSVersMin: utls.VersionTLS12,
				TLSVersMax: utls.VersionTLS13,
			}, nil
		},
	}
}

// proxyForRequest reads CPA's host-managed auth proxy override. "direct" and
// "none" disable ambient proxies; an empty value delegates to the environment.
func proxyForRequest(req pluginapi.ExecutorRequest) (proxyURL string, direct bool) {
	if req.AuthMetadata == nil {
		return "", false
	}
	raw, ok := req.AuthMetadata["proxy_url"]
	if !ok {
		return "", false
	}
	value, ok := raw.(string)
	if !ok {
		return "", false
	}
	value = strings.TrimSpace(value)
	switch strings.ToLower(value) {
	case "":
		return "", false
	case "direct", "none":
		return "", true
	default:
		return value, false
	}
}

func parseProxyURL(raw string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	if !strings.Contains(raw, "://") {
		raw = "http://" + raw
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Hostname() == "" {
		return nil, errors.New("invalid upstream proxy URL")
	}
	switch strings.ToLower(parsed.Scheme) {
	case "http", "https", "socks5", "socks5h":
		return parsed, nil
	default:
		return nil, fmt.Errorf("unsupported upstream proxy scheme %q", parsed.Scheme)
	}
}

func resolveChatProxy(plan requestPlan) (*url.URL, error) {
	if plan.DirectProxy {
		return nil, nil
	}
	if plan.ProxyURL != "" {
		return parseProxyURL(plan.ProxyURL)
	}
	return nil, nil
}

var (
	bunClientMu sync.Mutex
	bunClients  = map[string]*http.Client{}
)

func bunClientForPlan(plan requestPlan) (*http.Client, error) {
	proxy, err := resolveChatProxy(plan)
	if err != nil {
		return nil, err
	}
	key := "direct"
	if proxy != nil {
		key = proxy.String()
	}
	bunClientMu.Lock()
	defer bunClientMu.Unlock()
	if client := bunClients[key]; client != nil {
		return client, nil
	}
	client, err := newBunHTTPClient(proxy, nil)
	if err != nil {
		return nil, err
	}
	bunClients[key] = client
	return client, nil
}

// directClientForPlan is a test seam; production uses bunClientForPlan.
var directClientForPlan = bunClientForPlan

// directTransportEnabled is set by the cgo bridge. The host-facing sender is
// only a fallback for injected offline tests.
var directTransportEnabled atomic.Bool

func EnableDirectTransport() { directTransportEnabled.Store(true) }

func directTransportActive() bool { return directTransportEnabled.Load() }

func newBunHTTPClient(proxy *url.URL, tlsBase *utls.Config) (*http.Client, error) {
	transport := &http.Transport{
		Proxy:                 nil,
		ForceAttemptHTTP2:     false,
		MaxIdleConns:          16,
		MaxIdleConnsPerHost:   8,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   directDialTimeout,
		ResponseHeaderTimeout: directHeaderTimeout,
		ExpectContinueTimeout: time.Second,
		DialTLSContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			raw, err := dialThroughProxy(ctx, proxy, addr)
			if err != nil {
				return nil, err
			}
			host, _, err := net.SplitHostPort(addr)
			if err != nil {
				_ = raw.Close()
				return nil, err
			}
			var cfg *utls.Config
			if tlsBase != nil {
				cfg = tlsBase.Clone()
			} else {
				cfg = &utls.Config{}
			}
			if cfg.ServerName == "" {
				cfg.ServerName = host
			}
			if cfg.MinVersion == 0 {
				cfg.MinVersion = utls.VersionTLS12
			}
			conn := utls.UClient(raw, cfg, bunClientHello(), false, true, true)
			handshakeCtx, cancel := context.WithTimeout(ctx, directDialTimeout)
			defer cancel()
			if err := conn.HandshakeContext(handshakeCtx); err != nil {
				_ = raw.Close()
				return nil, err
			}
			return conn, nil
		},
	}
	return &http.Client{Transport: transport}, nil
}

func dialThroughProxy(ctx context.Context, proxy *url.URL, addr string) (net.Conn, error) {
	if proxy == nil {
		dialer := &net.Dialer{Timeout: directDialTimeout, KeepAlive: 30 * time.Second}
		conn, err := dialer.DialContext(ctx, "tcp6", addr)
		if err == nil {
			return conn, nil
		}
		return dialer.DialContext(ctx, "tcp", addr)
	}
	switch strings.ToLower(proxy.Scheme) {
	case "http", "https":
		return dialHTTPProxy(ctx, proxy, addr)
	case "socks5", "socks5h":
		return dialSOCKS5Proxy(ctx, proxy, addr)
	default:
		return nil, fmt.Errorf("unsupported upstream proxy scheme %q", proxy.Scheme)
	}
}

type bufferedConn struct {
	net.Conn
	reader io.Reader
}

func (c *bufferedConn) Read(p []byte) (int, error) { return c.reader.Read(p) }

func proxyAddress(proxy *url.URL, defaultPort string) string {
	port := proxy.Port()
	if port == "" {
		port = defaultPort
	}
	return net.JoinHostPort(proxy.Hostname(), port)
}

func dialHTTPProxy(ctx context.Context, proxy *url.URL, addr string) (net.Conn, error) {
	scheme := strings.ToLower(proxy.Scheme)
	defaultPort := "80"
	if scheme == "https" {
		defaultPort = "443"
	}
	raw, err := (&net.Dialer{Timeout: directDialTimeout, KeepAlive: 30 * time.Second}).DialContext(ctx, "tcp", proxyAddress(proxy, defaultPort))
	if err != nil {
		return nil, err
	}
	if scheme == "https" {
		proxyConn := stdtls.Client(raw, &stdtls.Config{ServerName: proxy.Hostname(), MinVersion: stdtls.VersionTLS12})
		handshakeCtx, cancel := context.WithTimeout(ctx, directDialTimeout)
		err = proxyConn.HandshakeContext(handshakeCtx)
		cancel()
		if err != nil {
			_ = raw.Close()
			return nil, err
		}
		raw = proxyConn
	}
	connectReq := &http.Request{
		Method: http.MethodConnect,
		URL:    &url.URL{Opaque: addr},
		Host:   addr,
		Header: make(http.Header),
	}
	if proxy.User != nil {
		password, _ := proxy.User.Password()
		token := base64.StdEncoding.EncodeToString([]byte(proxy.User.Username() + ":" + password))
		connectReq.Header.Set("Proxy-Authorization", "Basic "+token)
	}
	if err := connectReq.Write(raw); err != nil {
		_ = raw.Close()
		return nil, errors.New("proxy CONNECT request failed")
	}
	reader := bufio.NewReader(raw)
	response, err := http.ReadResponse(reader, connectReq)
	if err != nil {
		_ = raw.Close()
		return nil, errors.New("proxy CONNECT response failed")
	}
	if response.StatusCode != http.StatusOK {
		_ = raw.Close()
		return nil, fmt.Errorf("proxy CONNECT failed with HTTP %d", response.StatusCode)
	}
	return &bufferedConn{Conn: raw, reader: reader}, nil
}

func dialSOCKS5Proxy(ctx context.Context, proxy *url.URL, addr string) (net.Conn, error) {
	var auth *xproxy.Auth
	if proxy.User != nil {
		password, _ := proxy.User.Password()
		auth = &xproxy.Auth{User: proxy.User.Username(), Password: password}
	}
	dialer, err := xproxy.SOCKS5("tcp", proxyAddress(proxy, "1080"), auth, &net.Dialer{Timeout: directDialTimeout, KeepAlive: 30 * time.Second})
	if err != nil {
		return nil, err
	}
	if contextDialer, ok := dialer.(xproxy.ContextDialer); ok {
		return contextDialer.DialContext(ctx, "tcp", addr)
	}
	return dialer.Dial("tcp", addr)
}

func directChatRequest(plan requestPlan) (*http.Request, context.CancelFunc, error) {
	ctx, cancel := context.WithCancel(context.Background())
	req, err := http.NewRequestWithContext(ctx, plan.HTTP.Method, plan.HTTP.URL, bytes.NewReader(plan.HTTP.Body))
	if err != nil {
		cancel()
		return nil, nil, errors.New("invalid OpenCode Zen chat request")
	}
	headers := make(http.Header, len(plan.HTTP.Headers)+1)
	for name, values := range plan.HTTP.Headers {
		headers[strings.ToLower(name)] = append([]string(nil), values...)
	}
	if headers.Get("accept") == "" {
		headers["accept"] = []string{"*/*"}
	}
	req.Header = headers
	return req, cancel, nil
}

func doDirectChat(plan requestPlan) (pluginapi.HTTPResponse, error) {
	var out pluginapi.HTTPResponse
	req, cancel, err := directChatRequest(plan)
	if err != nil {
		return out, &transportError{cause: err.Error()}
	}
	defer cancel()
	client, err := directClientForPlan(plan)
	if err != nil {
		return out, &transportError{cause: err.Error()}
	}
	resp, err := client.Do(req)
	if err != nil {
		return out, &transportError{cause: err.Error()}
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, directResponseLimit+1))
	if err != nil {
		return out, &transportError{cause: err.Error()}
	}
	if len(body) > directResponseLimit {
		return out, pluginabi.NewError("upstream_error", "OpenCode Zen response is too large", http.StatusBadGateway)
	}
	out.StatusCode = resp.StatusCode
	out.Headers = resp.Header.Clone()
	out.Body = body
	return out, nil
}

type directStream struct {
	body   io.ReadCloser
	cancel context.CancelFunc
	once   sync.Once
}

func (s *directStream) close() {
	s.once.Do(func() {
		if s.cancel != nil {
			s.cancel()
		}
		_ = s.body.Close()
	})
}

var (
	directStreamMu  sync.Mutex
	directStreamSeq atomic.Uint64
	directStreams   = map[string]*directStream{}
)

func registerDirectStream(body io.ReadCloser, cancel context.CancelFunc) string {
	id := directStreamPrefix + strconv.FormatUint(directStreamSeq.Add(1), 10)
	directStreamMu.Lock()
	directStreams[id] = &directStream{body: body, cancel: cancel}
	directStreamMu.Unlock()
	return id
}

func directStreamByID(id string) *directStream {
	directStreamMu.Lock()
	defer directStreamMu.Unlock()
	return directStreams[id]
}

func removeDirectStream(id string) *directStream {
	directStreamMu.Lock()
	defer directStreamMu.Unlock()
	stream := directStreams[id]
	delete(directStreams, id)
	return stream
}

func openDirectChatStream(plan requestPlan) (hostStreamResponse, error) {
	var out hostStreamResponse
	req, cancel, err := directChatRequest(plan)
	if err != nil {
		return out, &transportError{cause: err.Error()}
	}
	client, err := directClientForPlan(plan)
	if err != nil {
		cancel()
		return out, &transportError{cause: err.Error()}
	}
	resp, err := client.Do(req)
	if err != nil {
		cancel()
		return out, &transportError{cause: err.Error()}
	}
	out.StatusCode = resp.StatusCode
	out.Headers = resp.Header.Clone()
	out.StreamID = registerDirectStream(resp.Body, cancel)
	return out, nil
}

func readDirectStream(id string) (hostReadResponse, bool, error) {
	stream := directStreamByID(id)
	if stream == nil {
		return hostReadResponse{}, false, nil
	}
	buf := make([]byte, directReadChunk)
	for {
		n, err := stream.body.Read(buf)
		if n > 0 {
			payload := append([]byte(nil), buf[:n]...)
			if errors.Is(err, io.EOF) {
				if removed := removeDirectStream(id); removed != nil {
					removed.close()
				}
				return hostReadResponse{Payload: payload, Done: true}, true, nil
			}
			return hostReadResponse{Payload: payload}, true, nil
		}
		if errors.Is(err, io.EOF) {
			if removed := removeDirectStream(id); removed != nil {
				removed.close()
			}
			return hostReadResponse{Done: true}, true, nil
		}
		if err != nil {
			if removed := removeDirectStream(id); removed != nil {
				removed.close()
			}
			return hostReadResponse{}, true, &transportError{cause: err.Error()}
		}
	}
}

func closeDirectStream(id string) bool {
	stream := removeDirectStream(id)
	if stream == nil {
		return false
	}
	stream.close()
	return true
}
