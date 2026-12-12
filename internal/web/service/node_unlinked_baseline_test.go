package service

import (
	"testing"

	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/xray"
)

// Usage a node reports before the master links the client there is not billed, yet once
// linked every byte after the last unlinked tick is; dropping it lost a restart's payload.
func TestNodeUsageAfterLinkBillsFromTheLastUnlinkedTick(t *testing.T) {
	db := initTrafficTestDB(t)
	svc := &InboundService{}
	seedNodeRow(t, db, &model.Node{Id: 1, Name: "n1", Address: "127.0.0.1", Port: 2096, ApiToken: "tok", Enable: true})
	master := seedMasterInbound(t, db, "master-in", 40001,
		`{"email":"late@x","id":"11111111-1111-4111-8111-111111111111","subId":"late-sub","enable":true}`)
	if err := db.Create(&xray.ClientTraffic{InboundId: master.Id, Email: "late@x", Enable: true}).Error; err != nil {
		t.Fatalf("seed traffic: %v", err)
	}
	createNodeInbound(t, db, 1, "n1-in", 41001)
	settings := `{"clients":[{"email":"late@x","id":"11111111-1111-4111-8111-111111111111","subId":"late-sub","enable":true}]}`
	report := func(up int64) {
		syncNodeWithSettings(t, svc, 1, "n1-in", settings, xray.ClientTraffic{Email: "late@x", Up: up, Enable: true})
	}

	report(0)
	report(300)
	if got := readTraffic(t, db, "late@x"); got.Up != 0 {
		t.Fatalf("billed %d for usage on a node the master never linked the client to", got.Up)
	}
	var node model.Inbound
	if err := db.Where("tag = ?", "n1-in").First(&node).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.ClientInbound{ClientId: readClientRecord(t, db, "late@x").Id, InboundId: node.Id}).Error; err != nil {
		t.Fatalf("link: %v", err)
	}
	report(800)
	if got := readTraffic(t, db, "late@x"); got.Up != 500 {
		t.Fatalf("after the link up=%d, want the 500 bytes since the last unlinked tick", got.Up)
	}
}
