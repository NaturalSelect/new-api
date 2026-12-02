package service

import (
	"net/http"
	"net/url"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestNewProxyWebSocketDialerSelectsProxyByScheme(t *testing.T) {
	target, err := http.NewRequest(http.MethodGet, "https://api.example.com/v1/responses", nil)
	require.NoError(t, err)

	tests := []struct {
		name       string
		proxyURL   string
		wantScheme string
		wantHost   string
	}{
		{name: "http proxy", proxyURL: "http://user:pass@127.0.0.1:8080", wantScheme: "http", wantHost: "127.0.0.1:8080"},
		{name: "socks5 proxy", proxyURL: "socks5://127.0.0.1:1080", wantScheme: "socks5", wantHost: "127.0.0.1:1080"},
		{name: "socks5h proxy resolves through socks5", proxyURL: "socks5h://127.0.0.1:1080", wantScheme: "socks5", wantHost: "127.0.0.1:1080"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dialer, err := NewProxyWebSocketDialer(tt.proxyURL)
			require.NoError(t, err)
			require.NotZero(t, dialer.HandshakeTimeout)

			proxyURL, err := dialer.Proxy(target)
			require.NoError(t, err)
			require.NotNil(t, proxyURL)
			require.Equal(t, tt.wantScheme, proxyURL.Scheme)
			require.Equal(t, tt.wantHost, proxyURL.Host)
		})
	}
}

func TestNewProxyWebSocketDialerWithoutProxyUsesEnvironment(t *testing.T) {
	dialer, err := NewProxyWebSocketDialer("")
	require.NoError(t, err)
	require.NotNil(t, dialer.Proxy)
	require.NotZero(t, dialer.HandshakeTimeout)
}

func TestNewProxyWebSocketDialerRejectsUnsupportedProxy(t *testing.T) {
	for _, proxyURL := range []string{"https://127.0.0.1:8080", "ftp://127.0.0.1:21"} {
		_, err := NewProxyWebSocketDialer(proxyURL)
		require.Error(t, err, proxyURL)
	}
	_, err := NewProxyWebSocketDialer("http://[::1")
	var urlErr *url.Error
	require.ErrorAs(t, err, &urlErr)
}
