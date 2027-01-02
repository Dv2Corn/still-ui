package service

import (
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/xray"
)

// renewalReenables reports whether the client identified by email was switched
// off by the quota enforcement loop and would come back within its limits once
// newTotal and newExpiry are in effect. It is the single-client twin of the
// set-difference re-enable that BulkAdjust applies on a renewal (#5619); the
// client editor's save (/clients/update) and the single-field renewal setters
// are the renewal paths that still left a renewed client disabled, forcing the
// operator to flip the enable switch by hand.
//
// The check reads as disabled-by-quota only when the enforcement row itself
// carries the off switch AND lifecycleDisabledEmails attributes it to the
// lifecycle job, as the auto-renew does: a client the operator switched off by
// hand stays off even after its deadline passes. The post-update side is
// projected from the values this renewal writes — the traffic row's up/down
// counters are untouched by an update, so only total and expiry move.
func (s *ClientService) renewalReenables(email string, newTotal, newExpiry int64) bool {
	db := database.GetDB()
	var traffic xray.ClientTraffic
	if err := db.Where("email = ?", email).First(&traffic).Error; err != nil {
		return false // no enforcement row: the quota loop never switched this client off
	}
	if traffic.Enable {
		return false
	}

	// Was it the lifecycle job that switched it off? An expired client counts
	// only if its record was stamped at or after the deadline; an operator's
	// earlier disable was not (the same rule autoRenewClients applies).
	lifecycle, err := lifecycleDisabledEmails(db, []xray.ClientTraffic{traffic})
	if err != nil {
		return false
	}
	if _, ok := lifecycle[email]; !ok {
		return false // disabled by hand, not by the quota loop
	}

	// The renewed limits have to clear what every server of the client has counted.
	traffic.Total, traffic.ExpiryTime = newTotal, newExpiry
	still, err := depletedByAnyServer(db, []xray.ClientTraffic{traffic})
	if err == nil && len(still) == 0 {
		now := time.Now().UnixMilli()
		if newExpiry > 0 && newExpiry <= now {
			return false
		}
		return true
	}
	return false
}

// cutOffWhileSaving reports a client that a traffic tick switched off during its save, by the limits that
// the save replaced: under those it has now it would have stayed on.
func cutOffWhileSaving(email string, oldTotal, oldExpiry int64) (bool, error) {
	db := database.GetDB()
	var now []xray.ClientTraffic
	if err := db.Where("email = ? AND enable = ?", email, false).Find(&now).Error; err != nil || len(now) == 0 {
		return false, err
	}
	if depleted, err := depletedByAnyServer(db, now); err != nil || len(depleted) > 0 {
		return false, err
	}
	now[0].Total, now[0].ExpiryTime = oldTotal, oldExpiry
	depleted, err := depletedByAnyServer(db, now)
	return len(depleted) > 0, err
}

// storedTrafficLimits reads a client's enforcement row; the second result is
// false when the client has no row, in which case no quota state can be
// projected for it.
func storedTrafficLimits(email string) (total, expiry int64, ok bool) {
	var row xray.ClientTraffic
	if err := database.GetDB().Where("email = ?", email).First(&row).Error; err != nil {
		return 0, 0, false
	}
	return row.Total, row.ExpiryTime, true
}
