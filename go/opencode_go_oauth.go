package main

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

// The CPA bridge strips auth headers across origins, but the device exchange
// puts credentials in the body. Use a client that never replays the request.
type openCodeGoOAuthSender struct {
	hostProxy string
	storage   []byte
	metadata  map[string]any
}

func (s openCodeGoOAuthSender) Do(req pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error) {
	route, err := resolveProxyRoute(s.storage, s.metadata)
	if err == nil && !route.enabled {
		route, err = parseProxyRoute(s.hostProxy)
	}
	if err != nil {
		return pluginapi.HTTPResponse{}, errors.New("invalid OpenCode Go OAuth proxy configuration")
	}
	transport := http.DefaultTransport
	if route.enabled {
		transport = proxyTransportFor(route)
	}
	client := http.Client{
		Transport: transport,
		Timeout:   30 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	request, err := http.NewRequest(req.Method, req.URL, bytes.NewReader(req.Body))
	if err != nil {
		return pluginapi.HTTPResponse{}, errors.New("invalid OpenCode Go OAuth request")
	}
	request.Header = req.Headers.Clone()
	response, err := client.Do(request)
	if err != nil {
		return pluginapi.HTTPResponse{}, errors.New("OpenCode Go OAuth endpoint could not be reached")
	}
	defer response.Body.Close()
	const maxResponseBytes = 1 << 20
	body, err := io.ReadAll(io.LimitReader(response.Body, maxResponseBytes+1))
	if err != nil || len(body) > maxResponseBytes {
		return pluginapi.HTTPResponse{}, errors.New("invalid OpenCode Go OAuth response body")
	}
	return pluginapi.HTTPResponse{StatusCode: response.StatusCode, Headers: response.Header.Clone(), Body: body}, nil
}
