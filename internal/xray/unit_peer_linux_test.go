package xray

import (
	"context"
	"errors"
	"net"
	"os"
	"strconv"
	"testing"
	"time"
)

func TestUnitDialRequiresRunningMainPID(t *testing.T) {
	f := setupFakeUnit(t)
	f.pid = 0
	proc := NewProcess(&Config{})
	api := &XrayAPI{}
	if err := api.InitForProcess(19890, proc); err != nil {
		t.Fatal(err)
	}
	defer api.Close()
	if api.IsConnectedFor(proc) {
		t.Fatal("unit without MainPID should not reuse the gRPC transport")
	}
	dial := api.processBoundDialer(proc, api.connGen)
	if conn, err := dial(t.Context(), "invalid"); !errors.Is(err, ErrXrayNotRunning) {
		if conn != nil {
			conn.Close()
		}
		t.Fatalf("dial with no MainPID: %v", err)
	}
	f.pid = 23
	if err := verifyUnitTCPPeer(t.Context(), proc.unit, 22, nil, nil); !errors.Is(err, ErrXrayNotRunning) {
		t.Fatalf("replaced MainPID: %v", err)
	}
	if err := verifyUnitTCPPeer(t.Context(), proc.unit, 23, nil, nil); !errors.Is(err, ErrSocketOwnershipUnavailable) {
		t.Fatalf("missing ControlGroup: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	systemctlCommand = func(ctx context.Context, _ ...string) ([]byte, error) {
		return nil, ctx.Err()
	}
	if err := verifyUnitTCPPeer(ctx, proc.unit, 23, nil, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled unit check: %v", err)
	}
}

// Run in an isolated systemd test machine with a separate Xray service
// under another UID and the panel's normal capability bounding set.
func TestSplitServiceAPIPeer(t *testing.T) {
	raw := os.Getenv("XRAY_TEST_UNIT_API_PORT")
	if raw == "" {
		t.Skip("set XRAY_TEST_UNIT_API_PORT and XUI_XRAY_UNIT for a standalone test core")
	}
	port, err := strconv.Atoi(raw)
	if err != nil || !UnitMode() {
		t.Fatal("expected a test unit and an API port")
	}
	proc := NewProcess(&Config{})
	api := &XrayAPI{}
	if err := api.InitForProcess(port, proc); err != nil {
		t.Fatal(err)
	}
	defer api.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if err := api.ProbeReadOnly(ctx, true, false, ""); err != nil {
		t.Fatal(err)
	}
	if _, _, err := api.GetTraffic(); err != nil {
		t.Fatal(err)
	}
	// A second loopback listener in the panel's own cgroup is not the core.
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	dial := api.processBoundDialer(proc, api.connGen)
	conn, err := dial(ctx, ln.Addr().String())
	if conn != nil {
		conn.Close()
	}
	if !errors.Is(err, ErrXrayEndpointOwnership) {
		t.Fatalf("foreign listener: %v", err)
	}
}
