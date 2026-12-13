package service

import (
	"path/filepath"
	"testing"

	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
)

// A dirty node's usage merges through the fenced path; it must bill at the node's
// multiplier like a clean tick, or edits leave raw bytes in client totals for good.
func TestFencedNodeUsageBillsAtTheNodeMultiplier(t *testing.T) {
	for _, revision := range []string{"", "revision"} {
		t.Run("revision="+revision, func(t *testing.T) {
			db, node, inbounds := scheduledSharedFixture(t, filepath.Join(t.TempDir(), "fenced-billing.db"))
			if err := db.Model(node).Update("traffic_multiplier", 2.0).Error; err != nil {
				t.Fatal(err)
			}
			fence := &NodeConfigFence{}
			svc := &InboundService{}
			if err := runScheduledAccounting(t, svc, fence, node, scheduledSharedSnapshot(inbounds, revision, 100, 100), nil); err != nil {
				t.Fatal(err)
			}
			assertUpDown(t, readTraffic(t, db, scheduledSharedEmail), 100, 100, "clean tick seeds the baseline")
			if err := db.Model(node).Updates(map[string]any{"config_dirty": true, "config_dirty_at": 1}).Error; err != nil {
				t.Fatal(err)
			}
			if err := runScheduledAccounting(t, svc, fence, node, scheduledSharedSnapshot(inbounds, revision, 130, 130), nil); err != nil {
				t.Fatal(err)
			}
			assertUpDown(t, readTraffic(t, db, scheduledSharedEmail), 160, 160, "30 raw bytes on a x2 node while dirty")
			var baseline model.NodeClientTraffic
			if err := db.Where("node_id = ? AND email = ?", node.Id, scheduledSharedEmail).Take(&baseline).Error; err != nil ||
				baseline.Up != 130 || baseline.Down != 130 {
				t.Fatalf("baseline=%+v err=%v, want the raw node counter 130", baseline, err)
			}
		})
	}
}
