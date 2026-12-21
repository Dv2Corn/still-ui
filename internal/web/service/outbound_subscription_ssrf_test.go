package service

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/util/netsafe"
)

func TestSubscriptionFetchClientBlocksPrivateDial(t *testing.T) {
	client, err := subscriptionFetchClient("", 5*time.Second, false)
	if err != nil {
		t.Fatal(err)
	}
	defer client.CloseIdleConnections()

	ctx := netsafe.ContextWithAllowPrivate(context.Background(), false)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://127.0.0.1:1/", nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}

	_, err = client.Do(req)
	if err == nil {
		t.Fatal("the fetch client dialed a private address instead of blocking it")
	}
	if !strings.Contains(err.Error(), "blocked private") {
		t.Fatalf("expected an SSRF-guard block, got a plain dial error: %v", err)
	}
}

func TestSubscriptionFetchClientDoesNotBypassSelectedBridge(t *testing.T) {
	if client, err := subscriptionFetchClient("socks5://%zz", time.Second, false); err == nil || client != nil {
		t.Fatal("invalid bridge produced a fetch client")
	}

	var reached atomic.Bool
	provider := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		reached.Store(true)
	}))
	defer provider.Close()
	bridge, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	client, err := subscriptionFetchClient("socks5://"+bridge.Addr().String(), 2*time.Second, false)
	if closeErr := bridge.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	if err != nil {
		t.Fatal(err)
	}
	defer client.CloseIdleConnections()
	ctx := netsafe.ContextWithAllowPrivate(t.Context(), true)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, provider.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	if resp, err := client.Do(req); err == nil {
		resp.Body.Close()
		t.Fatal("fetch succeeded after the selected bridge stopped")
	}
	if reached.Load() {
		t.Fatal("subscription provider reached directly")
	}
}
