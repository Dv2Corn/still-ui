package service

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/mhsanaei/3x-ui/v3/internal/xray"
)

func TestUnitAdoptsConfirmedInboundChanges(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("systemd units are Linux only")
	}
	dir := t.TempDir()
	t.Setenv("XUI_XRAY_UNIT", "still-xray-test")
	t.Setenv("XUI_XRAY_UNIT_FOLDER", dir)
	t.Setenv("XUI_BIN_FOLDER", dir)
	t.Setenv("PATH", dir)
	if err := os.WriteFile(filepath.Join(dir, "systemctl"), []byte("#!/bin/sh\necho ActiveState=active\necho MainPID=12345\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	cfg := configFromInbounds(t, `{"protocol":"socks","tag":"api","port":24001}`)
	active := xray.NewProcess(cfg)
	t.Cleanup(SetXrayProcessForTest(active))
	if err := active.PersistConfig(); err != nil {
		t.Fatal(err)
	}
	applied := (&XrayService{}).LocalRuntimeDeps().InboundApplied
	added := xray.InboundConfig{Tag: "live", Port: 24431, Protocol: "socks"}
	check := func(wantLive bool) {
		t.Helper()
		p := xray.AdoptRunningUnit()
		if p == nil {
			t.Fatal("unit config unavailable on panel restart")
		}
		in := p.GetConfig().InboundConfigs
		if len(in) == 0 || in[0].Tag != "api" || (wantLive && (len(in) != 2 || in[1].Tag != added.Tag || in[1].Port != added.Port)) || (!wantLive && len(in) != 1) {
			t.Fatalf("adopted inbounds %+v, want api and live=%t", in, wantLive)
		}
		current, err := os.ReadFile(filepath.Join(dir, "config.json"))
		if err != nil {
			t.Fatal(err)
		}
		lastGood, err := os.ReadFile(filepath.Join(dir, "config.last-good.json"))
		if err != nil || !bytes.Equal(current, lastGood) {
			t.Fatalf("rollback file differs after inbound change: %v", err)
		}
	}
	active.PutInbound(&added)
	applied(active)
	check(true)
	active.DropInbound(added.Tag)
	applied(active)
	check(false)

	// A late callback from another process must not replace the unit files.
	stale := xray.NewProcess(cfg)
	stale.PutInbound(&added)
	applied(stale)
	check(false)
	active.Retire()
	active.PutInbound(&added)
	applied(active)
	check(false)
}
