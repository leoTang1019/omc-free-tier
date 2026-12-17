package opencodezen

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	utls "github.com/bogdanfinn/utls"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

func extensionLabel(extension utls.TLSExtension) string {
	switch extension.(type) {
	case *utls.SNIExtension:
		return "sni"
	case *utls.ExtendedMasterSecretExtension:
		return "ems"
	case *utls.RenegotiationInfoExtension:
		return "renegotiation"
	case *utls.SupportedCurvesExtension:
		return "curves"
	case *utls.SupportedPointsExtension:
		return "points"
	case *utls.SessionTicketExtension:
		return "ticket"
	case *utls.ALPNExtension:
		return "alpn"
	case *utls.StatusRequestExtension:
		return "status"
	case *utls.SignatureAlgorithmsExtension:
		return "sigalgs"
	case *utls.SCTExtension:
		return "sct"
	case *utls.KeyShareExtension:
		return "keyshare"
	case *utls.PSKKeyExchangeModesExtension:
		return "psk_modes"
	case *utls.SupportedVersionsExtension:
		return "versions"
	default:
		return "unexpected"
	}
}

func TestBunClientHelloMatchesCapturedFingerprint(t *testing.T) {
	hello := bunClientHello()
	spec, err := hello.ToSpec()
	if err != nil {
		t.Fatalf("ToSpec() error = %v", err)
	}
	wantCiphers := []uint16{
		0x1301, 0x1302, 0x1303,
		0xc02b, 0xc02f, 0xc02c, 0xc030, 0xcca9, 0xcca8,
		0xc009, 0xc013, 0xc00a, 0xc014,
		0x009c, 0x009d, 0x002f, 0x0035,
	}
	if !reflect.DeepEqual(spec.CipherSuites, wantCiphers) {
		t.Fatalf("cipher suites = %#v, want %#v", spec.CipherSuites, wantCiphers)
	}
	if !reflect.DeepEqual(spec.CompressionMethods, []uint8{0}) {
		t.Fatalf("compression methods = %#v", spec.CompressionMethods)
	}
	var labels []string
	for _, extension := range spec.Extensions {
		labels = append(labels, extensionLabel(extension))
	}
	wantLabels := []string{
		"sni", "ems", "renegotiation", "curves", "points", "ticket", "alpn",
		"status", "sigalgs", "sct", "keyshare", "psk_modes", "versions",
	}
	if !reflect.DeepEqual(labels, wantLabels) {
		t.Fatalf("extensions = %#v, want %#v", labels, wantLabels)
	}
	alpn := spec.Extensions[6].(*utls.ALPNExtension)
	if !reflect.DeepEqual(alpn.AlpnProtocols, []string{"http/1.1"}) {
		t.Fatalf("ALPN = %#v", alpn.AlpnProtocols)
	}
	curves := spec.Extensions[3].(*utls.SupportedCurvesExtension)
	wantCurves := []utls.CurveID{utls.X25519MLKEM768, utls.X25519, utls.CurveP256, utls.CurveP384}
	if !reflect.DeepEqual(curves.Curves, wantCurves) {
		t.Fatalf("curves = %#v, want %#v", curves.Curves, wantCurves)
	}
	points := spec.Extensions[4].(*utls.SupportedPointsExtension)
	if !reflect.DeepEqual(points.SupportedPoints, []byte{utls.PointFormatUncompressed}) {
		t.Fatalf("points = %#v", points.SupportedPoints)
	}
	sigalgs := spec.Extensions[8].(*utls.SignatureAlgorithmsExtension)
	wantSigalgs := []utls.SignatureScheme{
		utls.ECDSAWithP256AndSHA256, utls.PSSWithSHA256, utls.PKCS1WithSHA256,
		utls.ECDSAWithP384AndSHA384, utls.PSSWithSHA384, utls.PKCS1WithSHA384,
		utls.PSSWithSHA512, utls.PKCS1WithSHA512, utls.Ed25519,
		utls.ECDSAWithP521AndSHA512, utls.PKCS1WithSHA1,
	}
	if !reflect.DeepEqual(sigalgs.SupportedSignatureAlgorithms, wantSigalgs) {
		t.Fatalf("signature algorithms = %#v, want %#v", sigalgs.SupportedSignatureAlgorithms, wantSigalgs)
	}
	keyshare := spec.Extensions[10].(*utls.KeyShareExtension)
	if len(keyshare.KeyShares) != 2 || keyshare.KeyShares[0].Group != utls.X25519MLKEM768 || keyshare.KeyShares[1].Group != utls.X25519 {
		t.Fatalf("key shares = %#v", keyshare.KeyShares)
	}
	versions := spec.Extensions[12].(*utls.SupportedVersionsExtension)
	if !reflect.DeepEqual(versions.Versions, []uint16{utls.VersionTLS13, utls.VersionTLS12}) {
		t.Fatalf("supported versions = %#v", versions.Versions)
	}
}

func localBunClient(t *testing.T, server *httptest.Server) *http.Client {
	t.Helper()
	pool := x509.NewCertPool()
	pool.AddCert(server.Certificate())
	client, err := newBunHTTPClient(nil, &utls.Config{RootCAs: pool})
	if err != nil {
		t.Fatalf("newBunHTTPClient() error = %v", err)
	}
	return client
}

func startHTTP1TLSServer(t *testing.T, handler http.Handler) *httptest.Server {
	t.Helper()
	server := httptest.NewUnstartedServer(handler)
	server.TLS = &tls.Config{NextProtos: []string{"http/1.1"}}
	server.StartTLS()
	t.Cleanup(server.Close)
	return server
}

func TestBunTransportSendsLowercaseHTTP1Request(t *testing.T) {
	var gotProto, gotALPN, gotBody string
	var gotHeaders http.Header
	server := startHTTP1TLSServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotProto = r.Proto
		if r.TLS != nil {
			gotALPN = r.TLS.NegotiatedProtocol
		}
		gotHeaders = r.Header.Clone()
		body, _ := io.ReadAll(r.Body)
		gotBody = string(body)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"ok\":true}\n\n")
	}))
	client := localBunClient(t, server)
	plan := requestPlan{
		HTTP: pluginapi.HTTPRequest{
			Method: "POST",
			URL:    server.URL + "/v1/chat/completions",
			Headers: http.Header{
				"Authorization":      {"Bearer public"},
				"X-Opencode-Session": {"ses_test"},
				"B3":                 {"trace-span-1-test"},
			},
			Body: []byte(`{"model":"big-pickle"}`),
		},
		DirectProxy: true,
	}
	request, cancel, err := directChatRequest(plan)
	if err != nil {
		t.Fatalf("directChatRequest() error = %v", err)
	}
	defer cancel()
	response, err := client.Do(request)
	if err != nil {
		t.Fatalf("Do() error = %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", response.StatusCode)
	}
	if gotProto != "HTTP/1.1" {
		t.Fatalf("protocol = %q, want HTTP/1.1", gotProto)
	}
	if gotALPN != "http/1.1" {
		t.Fatalf("ALPN = %q, want http/1.1", gotALPN)
	}
	if gotBody != `{"model":"big-pickle"}` {
		t.Fatalf("body = %q", gotBody)
	}
	if gotHeaders.Get("Authorization") != "Bearer public" || gotHeaders.Get("X-Opencode-Session") != "ses_test" || gotHeaders.Get("B3") != "trace-span-1-test" {
		t.Fatalf("headers = %#v", gotHeaders)
	}
	if gotHeaders.Get("Accept") != "*/*" {
		t.Fatalf("Accept = %q", gotHeaders.Get("Accept"))
	}
}

func TestDirectStreamReadsThroughHostSeam(t *testing.T) {
	server := startHTTP1TLSServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"one\"}}]}\n\n")
		if flusher != nil {
			flusher.Flush()
		}
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"two\"}}]}\n\n")
		if flusher != nil {
			flusher.Flush()
		}
	}))
	client := localBunClient(t, server)
	previous := directClientForPlan
	directClientForPlan = func(requestPlan) (*http.Client, error) { return client, nil }
	t.Cleanup(func() { directClientForPlan = previous })

	plan := requestPlan{
		HTTP: pluginapi.HTTPRequest{
			Method:  "POST",
			URL:     server.URL + "/v1/chat/completions",
			Headers: http.Header{"Authorization": {"Bearer public"}},
			Body:    []byte(`{"model":"big-pickle"}`),
		},
		DirectProxy: true,
	}
	response, err := openDirectChatStream(plan)
	if err != nil {
		t.Fatalf("openDirectChatStream() error = %v", err)
	}
	if response.StatusCode != http.StatusOK || !strings.HasPrefix(response.StreamID, directStreamPrefix) {
		t.Fatalf("response = %+v", response)
	}
	var body strings.Builder
	for {
		chunk, err := readHostStream(response.StreamID)
		if err != nil {
			t.Fatalf("readHostStream() error = %v", err)
		}
		body.Write(chunk.Payload)
		if chunk.Done {
			break
		}
	}
	want := "data: {\"choices\":[{\"delta\":{\"content\":\"one\"}}]}\n\ndata: {\"choices\":[{\"delta\":{\"content\":\"two\"}}]}\n\n"
	if body.String() != want {
		t.Fatalf("streamed body = %q, want %q", body.String(), want)
	}
	if directStreamByID(response.StreamID) != nil {
		t.Fatal("completed direct stream remained registered")
	}
	closeHostStream(response.StreamID)
}

func TestProductionSenderUsesDirectChatTransport(t *testing.T) {
	previous := directClientForPlan
	called := false
	directClientForPlan = func(requestPlan) (*http.Client, error) {
		called = true
		return nil, errors.New("test transport")
	}
	t.Cleanup(func() { directClientForPlan = previous })

	plan := requestPlan{HTTP: pluginapi.HTTPRequest{Method: "POST", URL: zenChatBase + zenChatPath, Body: []byte(`{}`)}}
	_, err := sendChatRequest(plan, cpaSender{})
	var transport *transportError
	if !errors.As(err, &transport) {
		t.Fatalf("err = %#v", err)
	}
	if !called {
		t.Fatal("production sender did not use direct chat transport")
	}
}

func TestProxyForRequestAndParseProxy(t *testing.T) {
	for _, tc := range []struct {
		name       string
		metadata   map[string]any
		wantURL    string
		wantDirect bool
	}{
		{"absent", nil, "", false},
		{"proxy url", map[string]any{"proxy_url": " http://127.0.0.1:7897 "}, "http://127.0.0.1:7897", false},
		{"direct", map[string]any{"proxy_url": "direct"}, "", true},
		{"none", map[string]any{"proxy_url": "NONE"}, "", true},
		{"empty", map[string]any{"proxy_url": ""}, "", false},
		{"non-string", map[string]any{"proxy_url": 7}, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gotURL, gotDirect := proxyForRequest(pluginapi.ExecutorRequest{AuthMetadata: tc.metadata})
			if gotURL != tc.wantURL || gotDirect != tc.wantDirect {
				t.Fatalf("proxyForRequest() = %q, %v; want %q, %v", gotURL, gotDirect, tc.wantURL, tc.wantDirect)
			}
		})
	}
	parsed, err := parseProxyURL("127.0.0.1:7897")
	if err != nil || parsed.String() != "http://127.0.0.1:7897" {
		t.Fatalf("parseProxyURL() = %v, %v", parsed, err)
	}
	if _, err := parseProxyURL("ftp://127.0.0.1:21"); err == nil {
		t.Fatal("unsupported proxy scheme was accepted")
	}
	plan := requestPlan{ProxyURL: "http://127.0.0.1:7897", DirectProxy: true}
	proxy, err := resolveChatProxy(plan)
	if err != nil || proxy != nil {
		t.Fatalf("direct override resolved to %v, %v", proxy, err)
	}
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:7897")
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:7897")
	proxy, err = resolveChatProxy(requestPlan{HTTP: pluginapi.HTTPRequest{URL: "https://opencode.ai/chat"}})
	if err != nil || proxy != nil {
		t.Fatalf("ambient proxy resolved to %v, %v; want direct", proxy, err)
	}
}
