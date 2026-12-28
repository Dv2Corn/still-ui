package service

import (
	"testing"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
)

// A client row stamped apart from its settings fails the fenced usage match, so a
// node's first counters after adoption become the baseline and are never billed.
func TestAddInboundClientRowSharesSettingsCreatedAt(t *testing.T) {
	setupBulkDB(t)
	svc := &InboundService{}
	ib, _, err := svc.AddInbound(&model.Inbound{
		UserId: 1, Tag: "created-at", Port: 43091, Enable: true, Protocol: model.VLESS,
		Settings:       `{"clients":[{"id":"62696c6c-6564-4065-b265-5f5f5f5f5f5f","email":"stamp@e2e","enable":true}],"decryption":"none"}`,
		StreamSettings: `{"network":"tcp","security":"none"}`,
	})
	if err != nil {
		t.Fatal(err)
	}
	settings, err := svc.GetClients(ib)
	if err != nil || len(settings) != 1 || settings[0].CreatedAt == 0 {
		t.Fatalf("settings clients = %+v, %v", settings, err)
	}
	var row model.ClientRecord
	if err := database.GetDB().Where("email = ?", "stamp@e2e").First(&row).Error; err != nil {
		t.Fatal(err)
	}
	if row.CreatedAt != settings[0].CreatedAt {
		t.Fatalf("client row createdAt %d, settings %d", row.CreatedAt, settings[0].CreatedAt)
	}
}
