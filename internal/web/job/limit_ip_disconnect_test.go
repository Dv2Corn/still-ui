package job

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/logger"
	"github.com/mhsanaei/3x-ui/v3/internal/xray"

	"github.com/xtls/xray-core/app/proxyman/command"
	"github.com/xtls/xray-core/proxy/vless"
	"google.golang.org/grpc"
	"gorm.io/gorm"
)

// A reverse client has to be left alone: the cycle drops its reverse outbound
// handler and re-adds an account without a reverse, which no retry restores.
func TestDisconnectClientTemporarilySkipsReverseClient(t *testing.T) {
	setupIntegrationDB(t)

	const email = "rev-limit-probe"
	inbound := &model.Inbound{
		Id:       1,
		Protocol: model.VLESS,
		Tag:      "rev-limit-probe-tag",
		Settings: `{"clients":[]}`,
	}
	clients := []model.Client{{Email: email, ID: "11111111-1111-1111-1111-111111111111", Reverse: &model.ClientReverse{Tag: "rev-out"}}}

	(&CheckClientIpJob{}).disconnectClientTemporarily(inbound, email, disconnectInbound{clients: clients})

	var skipped, attempted bool
	for _, line := range logger.GetLogs(500, "warning") {
		if strings.Contains(line, "Not disconnecting "+email) {
			skipped = true
		}
		if strings.Contains(line, "Failed to remove user "+email) {
			attempted = true
		}
	}
	if attempted {
		t.Fatal("a reverse client must not be removed and re-added")
	}
	if !skipped {
		t.Fatal("the skip must be reported, not silent")
	}
}

// The protocol gate must let hysteria through: XrayAPI supports it, and the
// skip left over-limit Hysteria2 sessions alive until the fail2ban ban caught up.
func TestDisconnectClientTemporarilyAllowsHysteria(t *testing.T) {
	setupIntegrationDB(t)

	const email = "hy2-limit-probe"
	inbound := &model.Inbound{
		Id:       1,
		Protocol: model.Hysteria,
		Tag:      "hy2-limit-probe-tag",
		Settings: `{"clients":[]}`,
	}
	clients := []model.Client{{Email: email, Auth: "secret"}}

	(&CheckClientIpJob{}).disconnectClientTemporarily(inbound, email, disconnectInbound{clients: clients})

	var unsupported, attempted bool
	for _, line := range logger.GetLogs(500, "warning") {
		if strings.Contains(line, "Temporary disconnect is not supported for protocol hysteria") {
			unsupported = true
		}
		if strings.Contains(line, "Failed to remove user "+email) {
			attempted = true
		}
	}
	if unsupported {
		t.Fatal("hysteria was rejected by the protocol gate")
	}
	if !attempted {
		t.Fatal("expected a remove attempt against the Xray API for hysteria")
	}
}

// fakeCoreAPI stands in for the core's HandlerService: it records the user
// operations it is asked for and runs onOp inside each, where another job would act.
type fakeCoreAPI struct {
	command.UnimplementedHandlerServiceServer
	mu    sync.Mutex
	ops   []string
	tags  []string
	onOp  func(op string)
	onAdd func(vlessID string)
	// failAdd makes the core refuse every AddUser; addExists answers it "already exists".
	failAdd    bool
	addExists  bool
	failRemove bool

	opEmails  []string
	onOpEmail func(op, email string)
	testseed  map[string][]uint32
}

func (f *fakeCoreAPI) AlterInbound(_ context.Context, req *command.AlterInboundRequest) (*command.AlterInboundResponse, error) {
	operation, err := req.Operation.GetInstance()
	if err != nil {
		return nil, err
	}
	op := "add"
	email := ""
	if rem, ok := operation.(*command.RemoveUserOperation); ok {
		op = "remove"
		email = rem.GetEmail()
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if add, ok := operation.(*command.AddUserOperation); ok {
		email = add.GetUser().GetEmail()
		if account, err := add.GetUser().GetAccount().GetInstance(); err == nil {
			if vlessAccount, ok := account.(*vless.Account); ok {
				if f.testseed == nil {
					f.testseed = make(map[string][]uint32)
				}
				f.testseed[email] = vlessAccount.GetTestseed()
			}
		}
	}
	f.ops = append(f.ops, op)
	f.tags = append(f.tags, req.Tag)
	if add, ok := operation.(*command.AddUserOperation); ok && f.onAdd != nil {
		account, err := add.User.Account.GetInstance()
		if err != nil {
			return nil, err
		}
		if vlessAccount, ok := account.(*vless.Account); ok {
			f.onAdd(vlessAccount.Id)
		}
	}
	f.opEmails = append(f.opEmails, op+":"+req.GetTag()+":"+email)
	if f.onOp != nil {
		f.onOp(op)
	}
	if f.onOpEmail != nil {
		f.onOpEmail(op, email)
	}
	if op == "remove" && f.failRemove {
		return nil, errors.New("user not found")
	}
	if op == "add" && f.failAdd {
		return nil, errors.New("core refuses the user")
	}
	if op == "add" && f.addExists {
		return nil, errors.New("user already exists")
	}
	return &command.AlterInboundResponse{}, nil
}

func startFakeCoreAPI(t *testing.T, core *fakeCoreAPI) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := grpc.NewServer()
	command.RegisterHandlerServiceServer(server, core)
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)

	binDir := t.TempDir()
	t.Setenv("XUI_BIN_FOLDER", binDir)
	config := fmt.Sprintf(`{"inbounds":[{"tag":"api","port":%d}]}`, listener.Addr().(*net.TCPAddr).Port)
	if err := os.WriteFile(filepath.Join(binDir, "config.json"), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
}

// Whatever took the client out of service since the scan has already been to the core,
// so the account must not come back.
func TestDisconnectClientTemporarilyDoesNotRestoreDroppedClient(t *testing.T) {
	const email = "readd-probe"
	trafficJobDisables := func(db *gorm.DB, _ *model.Inbound) error {
		return db.Model(&xray.ClientTraffic{}).Where("email = ?", email).Update("enable", false).Error
	}
	tests := []struct {
		name    string
		during  string
		drop    func(db *gorm.DB, inbound *model.Inbound) error
		wantOps []string
	}{
		{name: "still served", wantOps: []string{"remove", "add"}},
		{name: "expired while removed", during: "remove", drop: trafficJobDisables, wantOps: []string{"remove"}},
		{name: "expired while being re-added", during: "add", drop: trafficJobDisables, wantOps: []string{"remove", "add", "remove"}},
		{name: "disabled by the operator", during: "remove", wantOps: []string{"remove"}, drop: func(db *gorm.DB, _ *model.Inbound) error {
			return db.Model(&model.ClientRecord{}).Where("email = ?", email).Update("enable", false).Error
		}},
		{name: "detached from the inbound", during: "remove", wantOps: []string{"remove"}, drop: func(db *gorm.DB, inbound *model.Inbound) error {
			return db.Where("inbound_id = ?", inbound.Id).Delete(&model.ClientInbound{}).Error
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setupIntegrationDB(t)
			db := database.GetDB()
			inbound := seedLinkedInboundWithClient(t, "readd-probe-tag", email, 1)
			if err := db.Model(&model.ClientRecord{}).Where("email = ?", email).Update("enable", true).Error; err != nil {
				t.Fatal(err)
			}
			stored := `{"clients":[{"email":"` + email + `","id":"11111111-1111-1111-1111-111111111111","enable":true}]}`
			if err := db.Model(&model.Inbound{}).Where("id = ?", inbound.Id).Update("settings", stored).Error; err != nil {
				t.Fatal(err)
			}
			if err := db.Create(&xray.ClientTraffic{InboundId: inbound.Id, Email: email, Enable: true}).Error; err != nil {
				t.Fatal(err)
			}

			core := &fakeCoreAPI{}
			core.onOp = func(op string) {
				if op == tt.during {
					if err := tt.drop(db, inbound); err != nil {
						t.Error(err)
					}
				}
			}
			startFakeCoreAPI(t, core)

			clients := []model.Client{{Email: email, ID: "11111111-1111-1111-1111-111111111111", Enable: true}}
			(&CheckClientIpJob{}).disconnectClientTemporarily(inbound, email, disconnectInbound{clients: clients})

			core.mu.Lock()
			defer core.mu.Unlock()
			if !slices.Equal(core.ops, tt.wantOps) {
				t.Fatalf("core saw %v, want %v", core.ops, tt.wantOps)
			}
		})
	}
}

// An admin who rotates a client's credential after the scan has already sent the new one to
// the core; the re-add must restore that one, not the scan's copy of the retired credential.
func TestDisconnectClientTemporarilyRestoresTheStoredCredential(t *testing.T) {
	const email = "rotate-probe"
	const retired = "11111111-1111-1111-1111-111111111111"
	const current = "22222222-2222-2222-2222-222222222222"
	setupIntegrationDB(t)
	db := database.GetDB()
	inbound := seedLinkedInboundWithClient(t, "rotate-probe-tag", email, 1)
	if err := db.Model(&model.ClientRecord{}).Where("email = ?", email).Update("enable", true).Error; err != nil {
		t.Fatal(err)
	}
	rotated := `{"clients":[{"email":"` + email + `","id":"` + current + `","enable":true}]}`
	if err := db.Model(&model.Inbound{}).Where("id = ?", inbound.Id).Update("settings", rotated).Error; err != nil {
		t.Fatal(err)
	}
	var added []string
	core := &fakeCoreAPI{}
	core.onAdd = func(id string) { added = append(added, id) }
	core.onOp = func(string) {}
	startFakeCoreAPI(t, core)

	scan := []model.Client{{Email: email, ID: retired, Enable: true}}
	(&CheckClientIpJob{}).disconnectClientTemporarily(inbound, email, disconnectInbound{clients: scan})

	core.mu.Lock()
	defer core.mu.Unlock()
	if !slices.Equal(added, []string{current}) {
		t.Fatalf("core re-added ids %v, want only the stored %s", added, current)
	}
}

// After RemoveUser no failure may leave the client out of the core for good: a passing
// failure is retried at once, a lasting one stays owed and the next run puts the client back.
func TestDisconnectClientTemporarilyDoesNotStrandTheClient(t *testing.T) {
	const email = "strand-probe"
	const stored = `{"clients":[{"email":"` + email + `","id":"11111111-1111-1111-1111-111111111111","enable":true}]}`
	breakSettings := func(db *gorm.DB, inbound *model.Inbound, broken bool) error {
		settings := stored
		if broken {
			settings = `{"clients":[{"email":`
		}
		return db.Model(&model.Inbound{}).Where("id = ?", inbound.Id).Update("settings", settings).Error
	}
	breakServedCheck := func(db *gorm.DB, _ *model.Inbound, broken bool) error {
		from, to := "client_inbounds_gone", "client_inbounds"
		if broken {
			from, to = to, from
		}
		return db.Exec("ALTER TABLE " + from + " RENAME TO " + to).Error
	}
	for _, tc := range []struct {
		name string
		// fail breaks or mends what the restore needs; nil leaves the database alone.
		fail        func(db *gorm.DB, inbound *model.Inbound, broken bool) error
		healOnRetry bool
		failAdd     bool
		wantOps     []string
		wantOwed    bool
	}{
		{name: "the settings read fails once", fail: breakSettings, healOnRetry: true, wantOps: []string{"remove", "add"}},
		{name: "the settings read keeps failing", fail: breakSettings, wantOps: []string{"remove"}, wantOwed: true},
		{name: "the served check keeps failing", fail: breakServedCheck, wantOps: []string{"remove"}, wantOwed: true},
		{name: "the re-add fails", failAdd: true, wantOps: []string{"remove", "add", "add", "add"}, wantOwed: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setupIntegrationDB(t)
			db := database.GetDB()
			inbound := seedLinkedInboundWithClient(t, "strand-probe-tag", email, 1)
			if err := db.Model(&model.ClientRecord{}).Where("email = ?", email).Update("enable", true).Error; err != nil {
				t.Fatal(err)
			}
			if err := breakSettings(db, inbound, false); err != nil {
				t.Fatal(err)
			}
			mend := func() {
				if tc.fail != nil {
					if err := tc.fail(db, inbound, false); err != nil {
						t.Error(err)
					}
				}
			}
			oldPause := limitIPRetryPause
			limitIPRetryPause = func() {
				if tc.healOnRetry {
					mend()
				}
			}
			t.Cleanup(func() { limitIPRetryPause = oldPause })

			core := &fakeCoreAPI{failAdd: tc.failAdd}
			core.onOp = func(op string) {
				if op == "remove" && tc.fail != nil {
					if err := tc.fail(db, inbound, true); err != nil {
						t.Error(err)
					}
				}
			}
			startFakeCoreAPI(t, core)

			job := &CheckClientIpJob{}
			clients := []model.Client{{Email: email, ID: "11111111-1111-1111-1111-111111111111", Enable: true}}
			job.disconnectClientTemporarily(inbound, email, disconnectInbound{clients: clients})

			ops := func() []string {
				core.mu.Lock()
				defer core.mu.Unlock()
				return slices.Clone(core.ops)
			}
			if got := ops(); !slices.Equal(got, tc.wantOps) {
				t.Fatalf("core saw %v, want %v", got, tc.wantOps)
			}
			if got := len(job.owedRestores) == 1; got != tc.wantOwed {
				t.Fatalf("restores owed = %v, want owed %v", job.owedRestores, tc.wantOwed)
			}
			if !tc.wantOwed {
				return
			}
			// What failed works again, the inbound was renamed and the panel restarted (a new
			// job, the same core): the next run re-adds the client under the tag stored now.
			if !tc.healOnRetry {
				mend()
			}
			if err := db.Model(&model.Inbound{}).Where("id = ?", inbound.Id).Update("tag", "strand-probe-renamed").Error; err != nil {
				t.Fatal(err)
			}
			core.mu.Lock()
			core.failAdd = false
			core.mu.Unlock()
			next := &CheckClientIpJob{}
			next.settleOwedRestores()
			core.mu.Lock()
			lastOp, lastTag := core.ops[len(core.ops)-1], core.tags[len(core.tags)-1]
			core.mu.Unlock()
			if len(next.owedRestores) != 0 || lastOp != "add" || lastTag != "strand-probe-renamed" {
				t.Fatalf("after the next run: last op %s on %q, still owed %v; want the client re-added under the new tag", lastOp, lastTag, next.owedRestores)
			}
			again := &CheckClientIpJob{}
			again.settleOwedRestores()
			if got := ops(); len(got) != len(tc.wantOps)+1 {
				t.Fatalf("a settled restore was replayed: core saw %v", got)
			}
		})
	}
}

// A restore that fails while the stored list cannot be read must not replace that list: what
// an earlier panel run still owes is kept, and both are stored once the database answers.
func TestOwedRestoresAreNotOverwrittenWhileTheStoredListIsUnread(t *testing.T) {
	setupIntegrationDB(t)
	db := database.GetDB()
	earlier, later := owedRestore{InboundID: 1, Email: "earlier"}, owedRestore{InboundID: 2, Email: "later"}
	before := &CheckClientIpJob{owedRestores: []owedRestore{earlier}}
	before.saveOwedRestores()

	job := &CheckClientIpJob{}
	if err := db.Exec("ALTER TABLE settings RENAME TO settings_gone").Error; err != nil {
		t.Fatal(err)
	}
	job.owedRestores = append(job.owedRestores, later)
	job.saveOwedRestores()
	if err := db.Exec("ALTER TABLE settings_gone RENAME TO settings").Error; err != nil {
		t.Fatal(err)
	}
	if !job.owedUnsaved {
		t.Fatal("the job forgot it still has to store its list")
	}
	job.saveOwedRestores()

	after := &CheckClientIpJob{}
	after.loadOwedRestores()
	if !slices.Contains(after.owedRestores, earlier) || !slices.Contains(after.owedRestores, later) || len(after.owedRestores) != 2 {
		t.Fatalf("stored owed restores = %v, want both %v and %v", after.owedRestores, earlier, later)
	}
}

// When the served check fails right after the re-add, a commit may have removed the client
// meanwhile, so the restore is not done: it stays owed and the next run asks again.
func TestRestoreStaysOwedWhenTheCheckAfterTheReAddFails(t *testing.T) {
	for _, tc := range []struct {
		name      string
		addExists bool
		want      []string
	}{
		// Not known to be served: the user this re-add put back comes out until a later run can check.
		{"re-added", false, []string{"add", "remove"}},
		// A user something else put back is not this restore's to take out.
		{"already there", true, []string{"add"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const email = "after-add-probe"
			setupIntegrationDB(t)
			db := database.GetDB()
			inbound := seedLinkedInboundWithClient(t, "after-add-probe-tag", email, 1)
			if err := db.Model(&model.ClientRecord{}).Where("email = ?", email).Update("enable", true).Error; err != nil {
				t.Fatal(err)
			}
			if err := db.Model(&model.Inbound{}).Where("id = ?", inbound.Id).Update("settings", `{"clients":[{"email":"`+email+`","id":"11111111-1111-1111-1111-111111111111","enable":true}]}`).Error; err != nil {
				t.Fatal(err)
			}
			core := &fakeCoreAPI{addExists: tc.addExists}
			core.onOp = func(op string) {
				if op == "add" {
					if err := db.Exec("ALTER TABLE client_inbounds RENAME TO client_inbounds_gone").Error; err != nil {
						t.Error(err)
					}
				}
			}
			startFakeCoreAPI(t, core)
			var xrayAPI xray.XrayAPI
			if err := xrayAPI.Init((&CheckClientIpJob{}).resolveXrayAPIPort()); err != nil {
				t.Fatal(err)
			}
			defer xrayAPI.Close()
			if err := (&CheckClientIpJob{}).restoreRemovedClient(&xrayAPI, owedRestore{InboundID: inbound.Id, Email: email}, nil); err == nil {
				t.Fatal("the restore counted as done though the check after the re-add failed")
			}
			core.mu.Lock()
			defer core.mu.Unlock()
			if !slices.Equal(core.ops, tc.want) {
				t.Fatalf("core operations = %v, want %v", core.ops, tc.want)
			}
		})
	}
}

// The restore is stored before RemoveUser: a panel killed right after the removal comes back
// owing the client, and a restore that succeeds leaves nothing stored.
func TestDisconnectClientTemporarilyStoresTheRestoreBeforeRemoving(t *testing.T) {
	const email = "kill-probe"
	setupIntegrationDB(t)
	db := database.GetDB()
	inbound := seedLinkedInboundWithClient(t, "kill-probe-tag", email, 1)
	if err := db.Model(&model.ClientRecord{}).Where("email = ?", email).Update("enable", true).Error; err != nil {
		t.Fatal(err)
	}
	settings := `{"clients":[{"email":"` + email + `","id":"33333333-3333-3333-3333-333333333333","enable":true}]}`
	if err := db.Model(&model.Inbound{}).Where("id = ?", inbound.Id).Update("settings", settings).Error; err != nil {
		t.Fatal(err)
	}
	stored := func() string {
		var row model.Setting
		if err := db.Where("key = ?", owedRestoresKey).Limit(1).Find(&row).Error; err != nil {
			t.Fatal(err)
		}
		return row.Value
	}
	atRemove := ""
	core := &fakeCoreAPI{}
	core.onOp = func(op string) {
		if op == "remove" {
			atRemove = stored()
		}
	}
	startFakeCoreAPI(t, core)

	(&CheckClientIpJob{}).disconnectClientTemporarily(inbound, email, disconnectInbound{clients: []model.Client{{Email: email, Enable: true}}})

	if !strings.Contains(atRemove, `"email":"`+email+`"`) {
		t.Fatalf("stored owed restores when the core removed the client = %q, want %s owed", atRemove, email)
	}
	if after := stored(); after != "" {
		t.Fatalf("stored owed restores after a successful re-add = %q, want none", after)
	}
}

// A failed RemoveUser never settles a restore: the client may be out of the core already,
// from this call or an earlier one that still owes it.
func TestDisconnectClientTemporarilyKeepsTheRestoreOwedWhenRemoveFails(t *testing.T) {
	const email = "remove-fail-probe"
	setupIntegrationDB(t)
	inbound := seedLinkedInboundWithClient(t, "remove-fail-probe-tag", email, 1)
	core := &fakeCoreAPI{failRemove: true}
	core.onOp = func(string) {}
	startFakeCoreAPI(t, core)

	owed := owedRestore{InboundID: inbound.Id, Email: email}
	job := &CheckClientIpJob{owedRestores: []owedRestore{owed}}
	job.disconnectClientTemporarily(inbound, email, disconnectInbound{clients: []model.Client{{Email: email, Enable: true}}})

	next := &CheckClientIpJob{}
	next.loadOwedRestores()
	if !slices.Equal(job.owedRestores, []owedRestore{owed}) || !slices.Equal(next.owedRestores, []owedRestore{owed}) {
		t.Fatalf("owed after a failed remove: in memory %v, stored %v; want %v in both", job.owedRestores, next.owedRestores, owed)
	}
}

// A client resolved to a node's inbound is not in the local core: the job neither removes it
// nor owes its restore, so no run keeps retrying an AddUser the core cannot take.
func TestDisconnectClientTemporarilyLeavesNodeInboundsAlone(t *testing.T) {
	const email = "node-probe"
	setupIntegrationDB(t)
	db := database.GetDB()
	inbound := seedLinkedInboundWithClient(t, "node-probe-tag", email, 1)
	nodeID := 7
	settings := `{"clients":[{"email":"` + email + `","id":"44444444-4444-4444-4444-444444444444","enable":true}]}`
	if err := db.Model(&model.Inbound{}).Where("id = ?", inbound.Id).Updates(map[string]any{"settings": settings, "node_id": nodeID}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&model.ClientRecord{}).Where("email = ?", email).Update("enable", true).Error; err != nil {
		t.Fatal(err)
	}
	inbound.NodeID = &nodeID
	core := &fakeCoreAPI{failRemove: true, failAdd: true}
	core.onOp = func(string) {}
	startFakeCoreAPI(t, core)
	job := &CheckClientIpJob{}
	job.disconnectClientTemporarily(inbound, email, disconnectInbound{clients: []model.Client{{Email: email, Enable: true}}})
	for i := 0; i < 3; i++ {
		job.settleOwedRestores()
	}
	if len(job.owedRestores) != 0 || len(core.ops) != 0 {
		t.Errorf("owed after 3 runs = %v, core ops %v; want nothing owed and the core untouched", job.owedRestores, core.ops)
	}
}

// The re-add must carry the inbound's settings.testseed, as a restart does, or the
// client comes back with the default Vision padding. The seed is read once per inbound.
func TestDisconnectClientTemporarilyKeepsInboundTestseed(t *testing.T) {
	setupIntegrationDB(t)
	db := database.GetDB()
	seedA, seedB := []uint32{800, 400, 800, 128}, []uint32{900, 500, 900, 256}
	inbounds := []struct {
		tag, settings string
		protocol      model.Protocol
		emails        []string
		want          []uint32
	}{
		{"seed-a", `{"clients":[],"decryption":"none","testseed":[800,400,800,128]}`, model.VLESS, []string{"a1", "a2", "a3"}, seedA},
		{"seed-b", `{"clients":[],"decryption":"none","TestSeed":[900,500,900,256]}`, model.VLESS, []string{"b1"}, seedB},
		{"no-seed", `{"clients":[],"decryption":"none"}`, model.VLESS, []string{"n1"}, nil},
		{"vmess", `{"clients":[],"testseed":[800,400,800,128]}`, model.VMESS, []string{"v1"}, nil},
	}

	core := &fakeCoreAPI{}
	startFakeCoreAPI(t, core)
	cache := make(map[int]disconnectInbound)
	var wantOps []string
	for _, ib := range inbounds {
		inbound := seedLinkedInboundWithClient(t, ib.tag, ib.emails[0], 1)
		var clients []model.Client
		for _, email := range ib.emails {
			clients = append(clients, model.Client{Email: email, ID: "11111111-1111-1111-1111-111111111111", Flow: "xtls-rprx-vision", Enable: true})
		}
		data, err := json.Marshal(clients)
		if err != nil {
			t.Fatal(err)
		}
		inbound.Protocol, inbound.Settings = ib.protocol, strings.Replace(ib.settings, "[]", string(data), 1)
		if err := db.Model(inbound).Updates(map[string]any{"settings": inbound.Settings, "protocol": ib.protocol}).Error; err != nil {
			t.Fatal(err)
		}
		for i, email := range ib.emails {
			if i > 0 {
				client := &model.ClientRecord{Email: email, LimitIP: 1}
				if err := db.Create(client).Error; err != nil {
					t.Fatal(err)
				}
				if err := db.Create(&model.ClientInbound{ClientId: client.Id, InboundId: inbound.Id}).Error; err != nil {
					t.Fatal(err)
				}
			}
			if err := db.Model(&model.ClientRecord{}).Where("email = ?", email).Update("enable", true).Error; err != nil {
				t.Fatal(err)
			}
			if err := db.Create(&xray.ClientTraffic{InboundId: inbound.Id, Email: email, Enable: true}).Error; err != nil {
				t.Fatal(err)
			}
			entry := cachedDisconnectInbound(cache, inbound)
			(&CheckClientIpJob{}).disconnectClientTemporarily(inbound, email, entry)
			wantOps = append(wantOps, "remove", "add")
		}
	}

	core.mu.Lock()
	defer core.mu.Unlock()
	if !slices.Equal(core.ops, wantOps) {
		t.Fatalf("core saw %v, want %v", core.ops, wantOps)
	}
	for _, ib := range inbounds {
		for _, email := range ib.emails {
			if got := core.testseed[email]; ib.protocol == model.VLESS && !slices.Equal(got, ib.want) {
				t.Errorf("%s re-added with testseed %v, want %v", email, got, ib.want)
			}
		}
	}
	if len(cache) != len(inbounds) {
		t.Fatalf("cache holds %d inbounds, want %d", len(cache), len(inbounds))
	}
}

// Real processObserved scanner integration: publishes bans across multiple inbounds
// with populated Settings clients and verifies cached seeds, reverse skip, and stale guard.
func TestProcessObservedDisconnectsCarryCachedInboundTestseed(t *testing.T) {
	setupIntegrationDB(t)
	checkProcessObservedDisconnectsCarryCachedInboundTestseed(t)
}

func checkProcessObservedDisconnectsCarryCachedInboundTestseed(t *testing.T) {
	db := database.GetDB()
	type clientFixture struct {
		email string
		id    string
	}
	type seedSpec struct {
		tag      string
		port     int
		settings string
		clients  []clientFixture
	}
	specs := []seedSpec{
		{
			tag:  "scan-seed-a",
			port: 47101,
			settings: `{"decryption":"none","testseed":[800,400,800,128],"clients":[` +
				`{"id":"11111111-1111-4111-8111-111111110001","email":"a1@scan","flow":"xtls-rprx-vision","limitIp":1,"enable":true},` +
				`{"id":"11111111-1111-4111-8111-111111110002","email":"a2@scan","flow":"xtls-rprx-vision","limitIp":1,"enable":true},` +
				`{"id":"11111111-1111-4111-8111-111111110003","email":"arev@scan","flow":"xtls-rprx-vision","limitIp":1,"enable":true,"reverse":{"tag":"rev-out"}},` +
				`{"id":"11111111-1111-4111-8111-111111110004","email":"astale@scan","flow":"xtls-rprx-vision","limitIp":1,"enable":true}` +
				`]}`,
			clients: []clientFixture{
				{"a1@scan", "11111111-1111-4111-8111-111111110001"},
				{"a2@scan", "11111111-1111-4111-8111-111111110002"},
				{"arev@scan", "11111111-1111-4111-8111-111111110003"},
				{"astale@scan", "11111111-1111-4111-8111-111111110004"},
			},
		},
		{
			tag:      "scan-seed-b",
			port:     47102,
			settings: `{"decryption":"none","TestSeed":[900,500,900,256],"clients":[{"id":"11111111-1111-4111-8111-111111110005","email":"b1@scan","flow":"xtls-rprx-vision","limitIp":1,"enable":true}]}`,
			clients:  []clientFixture{{"b1@scan", "11111111-1111-4111-8111-111111110005"}},
		},
		{
			tag:      "scan-no-seed",
			port:     47103,
			settings: `{"decryption":"none","clients":[{"id":"11111111-1111-4111-8111-111111110006","email":"n1@scan","flow":"xtls-rprx-vision","limitIp":1,"enable":true}]}`,
			clients:  []clientFixture{{"n1@scan", "11111111-1111-4111-8111-111111110006"}},
		},
		{
			tag:      "scan-bad-seed",
			port:     47104,
			settings: `{"decryption":"none","testseed":[900,500,0,256],"clients":[{"id":"11111111-1111-4111-8111-111111110007","email":"bad1@scan","flow":"xtls-rprx-vision","limitIp":1,"enable":true}]}`,
			clients:  []clientFixture{{"bad1@scan", "11111111-1111-4111-8111-111111110007"}},
		},
	}

	now := time.Now().Unix()
	observed := make(map[string]map[string]int64)
	tagByEmail := make(map[string]string)
	for _, sp := range specs {
		ib := &model.Inbound{
			UserId:   1,
			Tag:      sp.tag,
			Port:     sp.port,
			Listen:   "0.0.0.0",
			Enable:   true,
			Protocol: model.VLESS,
			Settings: sp.settings,
		}
		if err := db.Create(ib).Error; err != nil {
			t.Fatal(err)
		}
		for i, cf := range sp.clients {
			tagByEmail[cf.email] = sp.tag
			cl := &model.ClientRecord{Email: cf.email, UUID: cf.id, Flow: "xtls-rprx-vision", LimitIP: 1, Enable: true}
			if err := db.Create(cl).Error; err != nil {
				t.Fatal(err)
			}
			if err := db.Create(&model.ClientInbound{ClientId: cl.Id, InboundId: ib.Id}).Error; err != nil {
				t.Fatal(err)
			}
			if err := db.Create(&xray.ClientTraffic{InboundId: ib.Id, Email: cf.email, Enable: true}).Error; err != nil {
				t.Fatal(err)
			}
			ip1 := fmt.Sprintf("198.51.100.%d", sp.port%100*10+i*2+1)
			ip2 := fmt.Sprintf("198.51.100.%d", sp.port%100*10+i*2+2)
			seedClientIps(t, cf.email, []model.ClientIpEntry{{IP: ip1, Timestamp: now - 2}})
			observed[cf.email] = map[string]int64{ip1: now - 1, ip2: now}
		}
	}

	var disableErr error
	var disableRows int64
	core := &fakeCoreAPI{}
	core.onOpEmail = func(op, email string) {
		if op == "remove" && email == "astale@scan" {
			res := db.Model(&xray.ClientTraffic{}).Where("email = ?", email).Update("enable", false)
			disableErr, disableRows = res.Error, res.RowsAffected
		}
	}
	startFakeCoreAPI(t, core)

	j := NewCheckClientIpJob()
	if !j.processObserved(observed, true, true) {
		t.Fatal("expected processObserved to publish bans")
	}
	if disableErr != nil || disableRows != 1 {
		t.Fatalf("injected disable UPDATE = (rows=%d, err=%v), want (1, nil)", disableRows, disableErr)
	}

	core.mu.Lock()
	defer core.mu.Unlock()
	wantSeeds := map[string][]uint32{
		"a1@scan":   {800, 400, 800, 128},
		"a2@scan":   {800, 400, 800, 128},
		"b1@scan":   {900, 500, 900, 256},
		"n1@scan":   nil,
		"bad1@scan": nil,
	}
	for email, want := range wantSeeds {
		remIdx := slices.Index(core.opEmails, "remove:"+tagByEmail[email]+":"+email)
		addIdx := slices.Index(core.opEmails, "add:"+tagByEmail[email]+":"+email)
		if remIdx < 0 || addIdx < 0 || remIdx >= addIdx {
			t.Errorf("%s expected remove before add in %v (rem=%d add=%d)", email, core.opEmails, remIdx, addIdx)
		}
		if got := core.testseed[email]; !slices.Equal(got, want) {
			t.Errorf("%s re-added with testseed %v, want %v", email, got, want)
		}
	}
	for _, ev := range core.opEmails {
		if strings.Contains(ev, "arev@scan") {
			t.Fatalf("reverse client arev@scan was touched: %v", core.opEmails)
		}
		if ev == "add:scan-seed-a:astale@scan" {
			t.Fatalf("disabled client astale@scan was re-added: %v", core.opEmails)
		}
	}
	if !slices.Contains(core.opEmails, "remove:scan-seed-a:astale@scan") {
		t.Fatalf("expected remove for astale@scan in %v", core.opEmails)
	}
}

// One scan can re-add many clients of one large inbound; its settings must be read
// once for all of them, not once per client.
func BenchmarkCachedDisconnectInbound(b *testing.B) {
	clients := make([]map[string]any, 20000)
	for i := range clients {
		clients[i] = map[string]any{"id": fmt.Sprintf("%08d-1111-4111-8111-111111111111", i), "email": fmt.Sprintf("user-%d@example.test", i), "flow": "xtls-rprx-vision", "enable": true}
	}
	data, _ := json.Marshal(map[string]any{"clients": clients, "decryption": "none", "testseed": []int{800, 400, 800, 128}})
	inbound := &model.Inbound{Id: 1, Protocol: model.VLESS, Settings: string(data)}
	for _, readds := range []int{1, 100} {
		b.Run(fmt.Sprintf("%d re-adds", readds), func(b *testing.B) {
			for b.Loop() {
				cache := make(map[int]disconnectInbound)
				for range readds {
					if entry := cachedDisconnectInbound(cache, inbound); len(entry.testseed) != 4 {
						b.Fatal("testseed not read")
					}
				}
			}
		})
	}
}
