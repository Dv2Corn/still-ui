package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/testxray"
	"github.com/mhsanaei/3x-ui/v3/internal/util/wirecodec"
	"github.com/mhsanaei/3x-ui/v3/internal/xray"
)

func pushGuardTestService(t *testing.T) *InboundService {
	t.Helper()
	setupConflictDB(t)
	mgr := useTestRuntimeManager(t)
	mgr.SetLocalRuntimeOverride(&fakeNodeRuntime{})
	return &InboundService{FromNodeSync: true}
}

// With the panel and the subscription server on 443, a REALITY target name on 443 passes
// only when it resolves to public addresses; any other name on one of the node's own ports
// (127.0.0.1.nip.io reaches loopback by dial time), loopback and this host's own addresses
// are refused.
func TestPushedRelayTargetsOnTheNodesOwnPorts(t *testing.T) {
	push := pushGuardTestService(t)
	settings := &SettingService{}
	if err := settings.SetPort(443); err != nil {
		t.Fatal(err)
	}
	if err := settings.setInt("subPort", 443); err != nil {
		t.Fatal(err)
	}
	resolved := map[string]string{"www.nvidia.com": "23.215.0.136", "sub.example.com": "93.184.215.14", "rebind.example.com": "127.0.0.1", "lan.example.com": "192.168.1.10"}
	old := pushGuardLookup
	pushGuardLookup = func(_ context.Context, host string) ([]net.IPAddr, error) {
		if ip, ok := resolved[host]; ok {
			return []net.IPAddr{{IP: net.ParseIP(ip)}}, nil
		}
		return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
	}
	t.Cleanup(func() { pushGuardLookup = old })

	reality := func(port int, target string) *model.Inbound {
		return &model.Inbound{
			Enable: true, Port: port, Protocol: model.VLESS, Settings: vlessSettings,
			StreamSettings: `{"network":"tcp","security":"reality","realitySettings":{"target":"` + target + `"}}`,
		}
	}
	for i, target := range []string{"www.nvidia.com:443", "1.1.1.1:443", "sub.example.com:8443"} {
		if _, _, err := push.AddInbound(reality(44420+i, target)); err != nil && strings.Contains(err.Error(), "may not set") {
			t.Errorf("public REALITY target %q refused: %v", target, err)
		}
	}
	refused := map[string]string{
		"127.0.0.1.nip.io:62789":  "REALITY target",
		"rebind.example.com:443":  "REALITY target",
		"lan.example.com:443":     "REALITY target",
		"127.0.0.1:443":           "REALITY target",
		"[::1]:443":               "REALITY target",
		"localhost:443":           "REALITY target",
		"unknown.example.com:443": "REALITY target (its name does not resolve)",
	}
	if own := firstOwnPublicIP(); own != "" {
		refused[net.JoinHostPort(own, "443")] = "REALITY target"
	}
	port := 44430
	for target, field := range refused {
		port++
		want := fmt.Sprintf("may not set %s to %q", field, target)
		if _, _, err := push.AddInbound(reality(port, target)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("AddInbound(%q) = %v, want %q", target, err, want)
		}
	}
	// The 443 exception is REALITY's only: a fallback dest name on an own port stays refused,
	// and Go's dialer reads a leading zero as the same port.
	for _, dest := range []string{"www.nvidia.com:443", "127.0.0.1.nip.io:062789"} {
		port++
		fb := &model.Inbound{Enable: true, Port: port, Protocol: model.VLESS, Settings: `{"clients":[],"decryption":"none","fallbacks":[{"dest":"` + dest + `"}]}`, StreamSettings: `{"network":"tcp"}`}
		if _, _, err := push.AddInbound(fb); err == nil || !strings.Contains(err.Error(), fmt.Sprintf("may not set fallback dest to %q", dest)) {
			t.Errorf("AddInbound(fallback %q) = %v", dest, err)
		}
	}
}

// firstOwnPublicIP returns a non-loopback address of this host's interfaces, if any.
func firstOwnPublicIP() string {
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && !n.IP.IsLoopback() && !n.IP.IsLinkLocalUnicast() {
			return n.IP.String()
		}
	}
	return ""
}

// A local fallback dest passes only as the address an enabled inbound here listens on: a
// row the master pushed itself (disabled, or on a foreign listen) must not open any host.
func TestPushedFallbackDestMustBeAnEnabledLocalInboundsAddress(t *testing.T) {
	push := pushGuardTestService(t)
	if _, _, err := push.AddInbound(&model.Inbound{Enable: false, Port: 45432, Protocol: model.VLESS, Settings: vlessSettings}); err != nil {
		t.Fatalf("push a disabled decoy: %v", err)
	}
	if _, _, err := push.AddInbound(&model.Inbound{Enable: true, Listen: "10.0.0.5", Port: 45435, Protocol: model.VLESS, Settings: vlessSettings}); err != nil {
		t.Fatalf("push a decoy listening on a foreign address: %v", err)
	}
	seedInboundConflict(t, "named", "metadata", 45436, model.VLESS, `{"network":"tcp"}`, vlessSettings)
	seedInboundConflict(t, "wildcard", "", 45433, model.VLESS, `{"network":"tcp"}`, vlessSettings)
	seedInboundConflict(t, "loopback", "127.0.0.1", 45434, model.VLESS, `{"network":"tcp"}`, vlessSettings)
	seedInboundConflict(t, "socket", "/dev/shm/in.sock,0666", 0, model.VLESS, `{"network":"tcp"}`, vlessSettings)
	seedInboundConflict(t, "on-the-panel-port", "", 2053, model.VLESS, `{"network":"tcp"}`, vlessSettings)

	port := 44440
	fallback := func(dest string) error {
		port++
		_, _, err := push.AddInbound(&model.Inbound{
			Enable: true, Port: port, Protocol: model.VLESS,
			Settings: `{"clients":[],"decryption":"none","fallbacks":[{"dest":` + dest + `}]}`, StreamSettings: `{"network":"tcp"}`,
		})
		return err
	}
	for _, dest := range []string{
		`"169.254.169.254:45432"`, `"127.0.0.1:45432"`, `45432`, `"10.0.0.5:45433"`, `"192.168.1.1:45434"`,
		`"10.0.0.5:45435"`, `"metadata:45436"`, `"127.0.0.1:2053"`, `"127.0.0.1:045433"`,
	} {
		if err := fallback(dest); err == nil || !strings.Contains(err.Error(), "may not set fallback dest") {
			t.Errorf("fallback dest %s = %v, want refused by the push guard", dest, err)
		}
	}
	for _, dest := range []string{`45433`, `"127.0.0.1:45433"`, `"127.0.0.1:45434"`, `"/dev/shm/in.sock"`} {
		if err := fallback(dest); err != nil {
			t.Errorf("fallback dest %s refused: %v", dest, err)
		}
	}
}

// A unix listen makes the core create and remove "<path>.lock" and bind a socket at that
// path, so a push may only keep the socket this node stores; its ",mode" may change.
func TestPushedUnixListenMustBeTheStoredOne(t *testing.T) {
	push := pushGuardTestService(t)
	for i, listen := range []string{"/etc/x-ui/victim,0666", "@abstract-name", "[/etc/x-ui/victim,0666]", "[ @abstract-name ]", " /tmp/x.sock"} {
		_, _, err := push.AddInbound(&model.Inbound{Enable: true, Port: 44450 + i, Listen: listen, Protocol: model.VLESS, Settings: vlessSettings})
		if want := "may not set listen to"; err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("pushed listen %q = %v, want %q", listen, err, want)
		}
	}

	for i, listen := range []string{"[::1]", " 0.0.0.0 "} {
		if _, _, err := push.AddInbound(&model.Inbound{Enable: true, Port: 44455 + i, Listen: listen, Protocol: model.VLESS, Settings: vlessSettings}); err != nil {
			t.Errorf("pushed IP listen %q refused: %v", listen, err)
		}
	}

	seedInboundConflict(t, "socket", "/dev/shm/in.sock,0600", 0, model.VLESS, `{"network":"tcp"}`, vlessSettings)
	var stored model.Inbound
	if err := database.GetDB().Where("tag = ?", "socket").First(&stored).Error; err != nil {
		t.Fatalf("load the stored socket inbound: %v", err)
	}
	keep := stored
	keep.Listen = "/dev/shm/in.sock,0666"
	if _, _, err := push.UpdateInbound(&keep); err != nil {
		t.Fatalf("pushing the stored socket with another mode: %v", err)
	}
	moved := stored
	moved.Listen = "/dev/shm/other.sock"
	if _, _, err := push.UpdateInbound(&moved); err == nil || !strings.Contains(err.Error(), `may not set listen to "/dev/shm/other.sock"`) {
		t.Fatalf("a push moved the socket: %v", err)
	}
}

// The panel reads every certificate path when it builds the core config (and in unit mode
// copies it for the core), so a push may name only this node's own certificates.
func TestPushedCertificatePathMustBeTheNodesOwn(t *testing.T) {
	push := pushGuardTestService(t)
	ownCert, ownKey := writeTestCertificate(t)
	if err := (&SettingService{}).SetCertFile(ownCert); err != nil {
		t.Fatal(err)
	}
	if err := (&SettingService{}).SetKeyFile(ownKey); err != nil {
		t.Fatal(err)
	}
	tls := func(port int, cert, key string) *model.Inbound {
		return &model.Inbound{
			Enable: true, Port: port, Protocol: model.VLESS, Settings: vlessSettings,
			StreamSettings: `{"network":"tcp","security":"tls","tlsSettings":{"certificates":[{"certificateFile":"` + cert + `","keyFile":"` + key + `"}]}}`,
		}
	}
	for i, file := range []string{"/etc/shadow", "/root/cert/../.ssh/id_ed25519", "cert/../../etc/shadow"} {
		want := fmt.Sprintf("may not set certificate file to %q", file)
		if _, _, err := push.AddInbound(tls(44460+i, file, file)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("pushed %q = %v, want %q", file, err, want)
		}
	}
	if _, _, err := push.AddInbound(tls(44470, ownCert, ownKey)); err != nil {
		t.Errorf("pushed node certificate %q refused: %v", ownCert, err)
	}
	// The guard admits the node's cert store; the file check after it may still refuse the path.
	certRoot := "/root/cert/vpn.example.com/fullchain.pem"
	if _, _, err := push.AddInbound(tls(44471, certRoot, certRoot)); err == nil || strings.Contains(err.Error(), "may not set") {
		t.Errorf("pushed %q = %v, want the guard to admit it and the file check to refuse it", certRoot, err)
	}
}

// serveInbounds stores rows and lets the running core have those that serve.
func serveInbounds(t *testing.T, rows map[*model.Inbound]bool) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("XUI_BIN_FOLDER", dir)
	if err := os.WriteFile(xray.GetBinaryPath(), []byte(testxray.CoreScript("26.10.21", true)), 0o755); err != nil {
		t.Fatal(err)
	}
	core := xray.NewTestProcess(&xray.Config{}, filepath.Join(dir, "core.json"))
	if err := core.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = core.Stop() })
	t.Cleanup(SetXrayProcessForTest(core))
	for row, serves := range rows {
		row.UserId = 1
		if row.Protocol == "" {
			row.Protocol, row.Settings, row.StreamSettings = model.VLESS, `{"clients":[],"decryption":"none"}`, `{"network":"tcp","security":"none"}`
		}
		if err := database.GetDB().Create(row).Error; err != nil {
			t.Fatal(err)
		}
		if serves {
			core.PutInbound(row.GenXrayInboundConfig())
		}
	}
}

func TestPushedFallbackLeadsToAnInboundThatServes(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a shell stub for the managed process")
	}
	setupConflictDB(t)
	useTestRuntimeManager(t).SetLocalRuntimeOverride(&fakeNodeRuntime{})
	serveInbounds(t, map[*model.Inbound]bool{
		{Tag: "site", Enable: true, Port: 44400}:                                  true,
		{Tag: "loopback", Enable: true, Port: 44408, Listen: "127.0.0.1"}:         true,
		{Tag: "other-loopback", Enable: true, Port: 44409, Listen: "127.0.0.2"}:   true,
		{Tag: "one-address", Enable: true, Port: 44401, Listen: "10.0.0.7"}:       true,
		{Tag: "socket", Enable: true, Port: 44402, Listen: "/run/site.sock,0666"}: true,
		{Tag: "abstract", Enable: true, Port: 44411, Listen: "@@site"}:            true,
		// The core binds these two elsewhere than at /run/docker.sock.
		{Tag: "links", Enable: true, Port: 44412, Listen: "/run/shm/../docker.sock"}:                                                                  true,
		{Tag: "commas", Enable: true, Port: 44413, Listen: "/run/docker.sock,a,b"}:                                                                    true,
		{Tag: "datagrams", Enable: true, Port: 44403, Protocol: model.Hysteria, Settings: `{"clients":[]}`, StreamSettings: `{"network":"hysteria"}`}: true,
		{Tag: "off", Port: 44404}:                                 false,
		{Tag: "not-started", Enable: true, Port: 44405}:           false,
		{Tag: "off-socket", Port: 44406, Listen: "/run/off.sock"}: false,
		{Tag: "sidecar-relay", Enable: true, Port: 44407, Protocol: model.MTProto, Settings: `{"clients":[]}`}: true,
		{Tag: "core-api-port", Enable: true, Port: 62789}:                                                      true,
	})
	push := &InboundService{FromNodeSync: true}
	for dest, accepted := range map[string]bool{
		`44400`:             true,
		`"44400"`:           true,
		`"127.0.0.1:44400"`: true,
		`"localhost:44400"`: true,
		`"[::1]:44400"`:     true,
		`"10.0.0.7:44401"`:  true,
		`44408`:             true,
		`"localhost:44409"`: false,
		`"127.0.0.2:44409"`: true,
		`"/run/site.sock"`:  true,
		// The core dials the name as it is given, and the system follows links in it before "..".
		`"/run/lock/../site.sock"`: false,
		`"/run/site.sock,other"`:   false,
		`"/run/docker.sock"`:       false,
		`"@@site"`:                 true,
		`"@site"`:                  false,
		`"www.example.com:443"`:    true,
		`"10.0.0.5:44400"`:         false,
		`"0.0.0.0:44400"`:          true,
		`44401`:                    false,
		`"10.0.0.7:44400"`:         false,
		`"/run/other.sock"`:        false,
		`44403`:                    false,
		`44404`:                    false,
		`44405`:                    false,
		`"/run/off.sock"`:          false,
		`44407`:                    false,
		`62789`:                    false,
	} {
		_, _, err := push.AddInbound(&model.Inbound{
			Tag: "host", Enable: true, Port: 44410, Protocol: model.VLESS, StreamSettings: `{"network":"tcp","security":"none"}`,
			Settings: fmt.Sprintf(`{"clients":[],"decryption":"none","fallbacks":[{"dest":%s}]}`, dest),
		})
		if refused := errors.Is(err, wirecodec.InboundFallbackInvalid); refused == accepted || accepted && err != nil {
			t.Errorf("a fallback to %s: %v, want accepted=%t", dest, err, accepted)
		}
		if err := database.GetDB().Where("tag = ?", "host").Delete(&model.Inbound{}).Error; err != nil {
			t.Fatal(err)
		}
	}
}

// The core's JSON reader folds more than ASCII case when it matches a key.
func TestPushedFieldsAreReadAsTheCoreReadsThem(t *testing.T) {
	setupConflictDB(t)
	useTestRuntimeManager(t).SetLocalRuntimeOverride(&fakeNodeRuntime{})
	for _, key := range []string{"realitySettings", "REALITYSETTINGS", "reality\u017fettings"} {
		stream := fmt.Sprintf(`{"network":"tcp","security":"reality",%q:{"target":"10.0.0.5:443"}}`, key)
		var read struct {
			RealitySettings struct{ Target string }
		}
		if err := json.Unmarshal([]byte(stream), &read); err != nil || read.RealitySettings.Target == "" {
			t.Fatalf("%q does not name the field: %v", key, err)
		}
		err := validatePushedInbound(nil, &model.Inbound{Protocol: model.VLESS, Settings: `{"clients":[]}`, StreamSettings: stream}, nil)
		if err == nil || !strings.Contains(err.Error(), "may not set REALITY target") {
			t.Errorf("%q: %v, want it refused", key, err)
		}
	}
}

// fallbackHost is a node with a host and an inbound "site" that the host falls back to; nothing serves on idle.
func fallbackHost(t *testing.T, idle string, siteOn bool, dest string) *syncedNode {
	t.Helper()
	host, site := identityInbound("in-443-tcp", 443, "host", oursUUID, 700), identityInbound("in-445-tcp", 445, "site", heldUUID, 5)
	host.StreamSettings, site.Enable = fallbackHostStream, siteOn
	n := newSyncedNode(t, "all", nil, host, site)
	n.remote.idle = idle
	n.fallBack("host", "site", dest)
	return n
}

func (n *syncedNode) fallBack(host, child, dest string) {
	n.t.Helper()
	if err := (&FallbackService{}).SetByMaster(n.row(host).Id, []FallbackInput{{ChildId: n.row(child).Id, Dest: dest}}); err != nil {
		n.t.Fatal(err)
	}
}

func (n *syncedNode) switchOn(remark string, on bool) {
	n.t.Helper()
	if _, err := n.svc.SetInboundEnable(n.row(remark).Id, on); err != nil {
		n.t.Fatal(err)
	}
}

func (n *syncedNode) expectDests(when string, want ...string) {
	n.t.Helper()
	there := n.remote.inbounds()
	host := slices.IndexFunc(there, func(ib model.Inbound) bool { return ib.Remark == "host" })
	if host < 0 {
		n.t.Fatalf("%s: the node has no host", when)
	}
	assertFallbackDests(n.t, when, there[host].Settings, want...)
}

// A rule to an inbound that is off leads nowhere, so its host gets it once that is on.
func TestHostGetsItsFallbackWhenTheInboundIsOn(t *testing.T) {
	n := fallbackHost(t, "445", false, "")
	n.sync()
	n.expectDests("while it is off")
	if reloadNode(t, n.node.Id).ConfigDirty {
		t.Error("the node still waits for its config")
	}
	n.switchOn("host", false)
	if n.remote.inbounds()[0].Enable {
		t.Error("the host is still on right after it was switched off")
	}
	n.switchOn("host", true)
	n.remote.idle = ""
	n.switchOn("site", true)
	n.sync()
	n.expectDests("once it is on", "127.0.0.1:445")

	// Off again, the rule stays: without it the host would be set up anew and drop its connections.
	n.switchOn("site", false)
	n.remote.idle = "445"
	n.edit("host", func(ib *model.Inbound) { ib.Total = 12345 })
	n.remote.writes(true)
	n.sync()
	n.expectDests("off again", "127.0.0.1:445")
	n.remote.mu.Lock()
	if slices.Contains(n.remote.log, "list") {
		t.Errorf("read every inbound of the node whole to change a total: %q", n.remote.log)
	}
	n.remote.mu.Unlock()
	if got := n.remote.inbounds()[0].Total; got != 12345 {
		t.Errorf("the host has a total of %d, want 12345", got)
	}
	n.remote.mu.Lock()
	n.remote.rows[1].Total = 777
	n.remote.mu.Unlock()
	n.tick()
	n.edit("host", func(ib *model.Inbound) { ib.ExpiryTime = 4102444800000 })
	n.sync()
	n.expectDests("edited on both sides", "127.0.0.1:445")
}

// The node's admin can switch the inbound on as well, and edit the host in the same moment.
func TestFallbackFollowsWhenTheNodeSwitchesItsInboundOn(t *testing.T) {
	site, host := identityInbound("in-445-tcp", 445, "site", heldUUID, 5), identityInbound("in-443-tcp", 443, "host", oursUUID, 700)
	host.StreamSettings, site.Enable = fallbackHostStream, false
	n := newSyncedNode(t, "all", nil, site, host)
	n.remote.idle = "445"
	n.fallBack("host", "site", "")
	n.sync()

	n.remote.idle = ""
	n.remote.mu.Lock()
	n.remote.rows[1].Enable, n.remote.rows[2].Total = true, 777
	n.remote.mu.Unlock()
	n.tick()
	n.tick()
	n.expectDests("once it is on", "127.0.0.1:445")
}

// Only the node knows that nothing serves there: its core is down, or another program has the port. Everything
// else about the host still arrives, and the rule is tried again after its delay.
func TestARefusedFallbackHoldsBackNothingElse(t *testing.T) {
	for name, tc := range map[string]struct {
		siteOn bool
		dest   string
	}{
		"an inbound that did not start": {siteOn: true},
		"a typed address nobody has":    {dest: "127.0.0.1:445"},
	} {
		t.Run(name, func(t *testing.T) {
			n := fallbackHost(t, "445", tc.siteOn, tc.dest)
			n.sync()
			n.switchOn("host", false)
			n.tick()
			if got, want := n.remote.state(), "1:in-443-tcp:443:host:700:off"; !strings.HasPrefix(got, want) {
				t.Errorf("the node has %s, want %s", got, want)
			}
			if !reloadNode(t, n.node.Id).ConfigDirty {
				t.Error("the missing rule is not owed any more")
			}
			n.remote.writes(true)
			n.tick()
			if again := n.remote.writes(false); len(again) > 0 {
				t.Errorf("pushed again before the delay has passed: %q", again)
			}
			n.remote.writes(true)
			n.sync()
			if again := n.remote.writes(false); len(again) != 1 {
				t.Errorf("a new try pushed %q, want the rule tried and the rest left alone", again)
			}
			n.remote.idle = ""
			n.sync()
			n.expectDests("once something serves there", "127.0.0.1:445")
			if reloadNode(t, n.node.Id).ConfigDirty {
				t.Error("the node still waits for its config")
			}
		})
	}
}

// Nobody listens on 8080 of the node. The rule beside that one is a working one that gets edited, or a new one.
func TestARefusedFallbackHoldsBackNoOtherRule(t *testing.T) {
	for name, tc := range map[string]struct {
		asV3130, there bool
		want           []string
	}{
		"an edited rule":            {there: true, want: []string{"127.0.0.1:445"}},
		"a new rule":                {want: []string{"127.0.0.1:445"}},
		"an edited rule on v3.13.0": {asV3130: true, there: true, want: []string{"127.0.0.1:445"}},
		"a new rule on v3.13.0":     {asV3130: true},
	} {
		t.Run(name, func(t *testing.T) {
			n := fallbackHost(t, "8080", true, "")
			n.remote.asV3130 = tc.asV3130
			if !tc.there {
				if err := (&FallbackService{}).SetByMaster(n.row("host").Id, nil); err != nil {
					t.Fatal(err)
				}
			}
			n.sync()
			if err := (&FallbackService{}).SetByMaster(n.row("host").Id, []FallbackInput{
				{ChildId: n.row("site").Id, Path: "/edited"}, {Dest: "127.0.0.1:8080"},
			}); err != nil {
				t.Fatal(err)
			}
			n.sync()
			n.sync()
			n.expectDests("beside a refused one", tc.want...)
			if rules := settingsFallbacks(n.remote.inbounds()[0].Settings); len(rules) == 1 && rules[0]["path"] != "/edited" {
				t.Errorf("the node has %v, want the edited rule", rules)
			}
			if !reloadNode(t, n.node.Id).ConfigDirty {
				t.Error("the refused rule is not owed any more")
			}
		})
	}
}

// The host is the older one; what it falls back to has to be there first.
func TestANodeSetUpAnewGetsTheHostLast(t *testing.T) {
	n := fallbackHost(t, "", true, "")
	n.sync()
	n.remote.knowsServing = true
	n.remote.restore(1)
	if err := database.GetDB().Where("1 = 1").Delete(&model.NodeInboundBase{}).Error; err != nil {
		t.Fatal(err)
	}
	if err := (&NodeService{}).MarkNodeDirty(n.node.Id); err != nil {
		t.Fatal(err)
	}
	n.remote.writes(true)
	n.sync()
	if got := n.remote.writes(false); len(got) != 2 {
		t.Errorf("made both with %q, want one request each", got)
	}
	n.expectDests("set up anew", "127.0.0.1:445")
}

// A new host is made on the node without the rule that nothing serves yet.
func TestANewHostDoesNotWaitForItsFallback(t *testing.T) {
	for _, asV3130 := range []bool{false, true} {
		n := fallbackHost(t, "445", true, "")
		n.remote.asV3130 = asV3130
		n.remote.mu.Lock()
		delete(n.remote.rows, 1)
		n.remote.mu.Unlock()
		n.edit("host", func(ib *model.Inbound) { ib.Total = 12345 })
		n.sync()
		if got := n.remote.state(); !strings.Contains(got, "in-443-tcp:443:host") {
			t.Errorf("a node of v3.13.0: %t: it has %s, want the host there too", asV3130, got)
		}
	}
}

// A host the node refuses for a reason of its own keeps its delay, whatever its rules.
func TestARefusedHostWithAFallbackIsNotPushedEveryPass(t *testing.T) {
	for _, asV3130 := range []bool{false, true} {
		n := fallbackHost(t, "445", true, "")
		n.remote.asV3130 = asV3130
		n.remote.refuse = func(ib *model.Inbound) bool {
			return ib.Remark == "host" && !strings.Contains(ib.Settings, "127.0.0.1:445")
		}
		n.setStatus("offline")
		n.edit("host", func(ib *model.Inbound) { ib.Total = 12345 })
		n.setStatus("online")
		n.remote.writes(true)
		for range 4 {
			n.tick()
		}
		if got := n.remote.writes(false); len(got) != 2 {
			t.Errorf("a node of v3.13.0: %t: pushed %d times in four passes, want once with the rule and once without: %q", asV3130, len(got), got)
		}
	}
}

// Each time a rule leaves or comes back the node sets the host up anew, which drops everyone on it.
func TestAWorkingFallbackStaysWhileItsInboundIsOff(t *testing.T) {
	const refusedBeside = "beside a refused one"
	for name, change := range map[string]func(*syncedNode){
		refusedBeside: func(n *syncedNode) {
			if err := (&FallbackService{}).SetByMaster(n.row("host").Id, []FallbackInput{{ChildId: n.row("site").Id}, {Dest: "127.0.0.1:8080"}}); err != nil {
				n.t.Fatal(err)
			}
		},
		"beside a new one to another that is off": func(n *syncedNode) {
			if err := (&FallbackService{}).SetByMaster(n.row("host").Id, []FallbackInput{{ChildId: n.row("site").Id}, {ChildId: n.row("later").Id, Path: "/later"}}); err != nil {
				n.t.Fatal(err)
			}
		},
		"with the host edited": func(n *syncedNode) {
			n.edit("host", func(ib *model.Inbound) { ib.Sniffing = `{"enabled":true,"destOverride":["http"]}` })
		},
	} {
		t.Run(name, func(t *testing.T) {
			host, site := identityInbound("in-443-tcp", 443, "host", oursUUID, 700), identityInbound("in-445-tcp", 445, "site", heldUUID, 5)
			later := identityInbound("in-446-tcp", 446, "later", privateUUID, 5)
			host.StreamSettings, later.Enable = fallbackHostStream, false
			n := newSyncedNode(t, "all", nil, host, site, later)
			n.remote.idle, n.remote.knowsServing = "8080", true
			n.fallBack("host", "site", "")
			n.sync()
			n.switchOn("site", false)
			change(n)
			n.expectDests("right after the change", "127.0.0.1:445")
			n.sync()
			n.sync()
			n.expectDests("while its inbound is off", "127.0.0.1:445")
			if owed := reloadNode(t, n.node.Id).ConfigDirty; owed != (name == refusedBeside) {
				t.Errorf("the node still waits for its config: %t", owed)
			}
		})
	}
}

// Its new port is another inbound's on the node, so the host stays in its old place for now.
func TestAHostInItsOldPlaceGetsTheRestWithoutItsFallback(t *testing.T) {
	n := fallbackHost(t, "445", true, "")
	n.sync()
	own := identityInbound("own", 446, "own", privateUUID, 0)
	own.Id = 9
	n.remote.mu.Lock()
	n.remote.rows[9] = &own
	n.remote.mu.Unlock()
	n.setStatus("offline")
	n.edit("host", func(ib *model.Inbound) { ib.Port, ib.Tag, ib.Total = 446, "in-446-tcp", 12345 })
	n.setStatus("online")
	n.sync()
	if got := n.remote.inbounds()[0]; got.Port != 443 || got.Total != 12345 {
		t.Errorf("the host has port %d and a total of %d, want 443 and 12345", got.Port, got.Total)
	}
}

// Two hosts that swap ports are tried where they are first, and none may stay set aside for a rule.
func TestHostsWithARefusedFallbackSwapPorts(t *testing.T) {
	for name, tags := range map[string][2]string{"tags of the panel": {"in-443-tcp", "in-444-tcp"}, "tags of their own": {"alpha", "beta"}} {
		for _, siteOn := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s, inbound on: %t", name, siteOn), func(t *testing.T) {
				first, second := identityInbound(tags[0], 443, "first", oursUUID, 700), identityInbound(tags[1], 444, "second", privateUUID, 5)
				site := identityInbound("in-445-tcp", 445, "site", heldUUID, 5)
				first.StreamSettings, second.StreamSettings, site.Enable = fallbackHostStream, fallbackHostStream, siteOn
				n := newSyncedNode(t, "all", nil, first, second, site)
				n.remote.idle = "445"
				n.fallBack("first", "site", "")
				n.fallBack("second", "site", "")
				n.sync()
				n.setStatus("offline")
				n.movePort("first", 555)
				n.movePort("second", 443)
				n.movePort("first", 444)
				n.setStatus("online")
				n.sync()
				there := n.remote.inbounds()
				if there[0].Port != 444 || there[1].Port != 443 || !there[0].Enable || !there[1].Enable {
					t.Fatalf("the node has %s, want the ports swapped and both on", n.remote.state())
				}
			})
		}
	}
}
