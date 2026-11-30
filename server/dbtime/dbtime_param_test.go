package dbtime_test

// Test methodology: the bound-parameter half of the UTC invariant. Each case
// stores rows through the plugin (so they are UTC text on SQLite) and then
// compares them against a cutoff that is deliberately left in a non-UTC
// zone, in every shape a caller can hand a time to GORM. The assertion is on
// which rows the database selects, on both backends, because the bug is in
// what SQLite compares, not in the Go value.

import (
	"database/sql"
	"testing"
	"time"

	"gorm.io/gorm"
)

// seedProbes stores three rows one hour apart ending at base, written from
// mixed zones, and returns the cutoff that separates the oldest from the
// other two.
func seedProbes(t *testing.T, db *gorm.DB) (cutoff time.Time) {
	t.Helper()

	base := time.Date(2026, 8, 22, 12, 0, 0, 0, time.UTC)
	if err := db.Create(&[]probe{
		{ID: "t-2h", OccurredAt: base.Add(-2 * time.Hour).In(west)},
		{ID: "t-1h", OccurredAt: base.Add(-1 * time.Hour).In(east)},
		{ID: "t-0h", OccurredAt: base},
	}).Error; err != nil {
		t.Fatalf("create: %v", err)
	}
	return base.Add(-90 * time.Minute)
}

// TestSQLite_ShouldCompareABoundTimeByInstantWhenTheCallerLeftItInALocalZone
// is the regression test for issue 284: a caller that passes time.Now()
// straight into a query, on a host that is not on UTC.
func TestSQLite_ShouldCompareABoundTimeByInstantWhenTheCallerLeftItInALocalZone(t *testing.T) {
	t.Parallel()

	for _, zone := range []*time.Location{east, west} {
		for _, tc := range []struct {
			name  string
			query func(db *gorm.DB, cutoff time.Time) *gorm.DB
		}{
			{"a time value", func(db *gorm.DB, cutoff time.Time) *gorm.DB {
				return db.Model(&probe{}).Where("occurred_at < ?", cutoff)
			}},
			{"a time pointer", func(db *gorm.DB, cutoff time.Time) *gorm.DB {
				return db.Model(&probe{}).Where("occurred_at < ?", &cutoff)
			}},
			{"a driver.Valuer holding a time", func(db *gorm.DB, cutoff time.Time) *gorm.DB {
				return db.Model(&probe{}).Where("occurred_at < ?", sql.NullTime{Time: cutoff, Valid: true})
			}},
			{"a named argument", func(db *gorm.DB, cutoff time.Time) *gorm.DB {
				return db.Model(&probe{}).Where("occurred_at < @cutoff", sql.Named("cutoff", cutoff))
			}},
			{"a raw statement", func(db *gorm.DB, cutoff time.Time) *gorm.DB {
				return db.Raw("SELECT id FROM probes WHERE occurred_at < ?", cutoff)
			}},
		} {
			t.Run(zone.String()+"/"+tc.name, func(t *testing.T) {
				t.Parallel()

				db := newDB(t)
				cutoff := seedProbes(t, db).In(zone)

				var ids []string
				if err := tc.query(db, cutoff).Pluck("id", &ids).Error; err != nil {
					t.Fatalf("query: %v", err)
				}
				if want := []string{"t-2h"}; !equal(ids, want) {
					t.Errorf("rows before cutoff = %v, want %v", ids, want)
				}
			})
		}
	}
}

func TestSQLite_ShouldClaimARowOnlyOnceWhenTheStampAndTheBoundAreInALocalZone(t *testing.T) {
	t.Parallel()

	// The claim-style update the reminder sweeps use: stamp the row unless
	// it was stamped inside the window. The second claim must lose.
	db := newDB(t)
	if err := db.Create(&probe{ID: "a"}).Error; err != nil {
		t.Fatalf("create: %v", err)
	}

	now := time.Date(2026, 8, 22, 12, 0, 0, 0, time.UTC).In(west)
	claim := func() int64 {
		res := db.Model(&probe{}).
			Where("id = ? AND (resolved_at IS NULL OR resolved_at <= ?)", "a", now.Add(-time.Hour)).
			Update("resolved_at", now)
		if res.Error != nil {
			t.Fatalf("claim: %v", res.Error)
		}
		return res.RowsAffected
	}

	if first, second := claim(), claim(); first != 1 || second != 0 {
		t.Errorf("claims affected %d then %d rows, want 1 then 0", first, second)
	}
}

func TestSQLite_ShouldDeleteByInstantWhenTheBoundIsInALocalZone(t *testing.T) {
	t.Parallel()

	db := newDB(t)
	cutoff := seedProbes(t, db).In(east)

	res := db.Where("occurred_at < ?", cutoff).Delete(&probe{})
	if res.Error != nil {
		t.Fatalf("delete: %v", res.Error)
	}
	if res.RowsAffected != 1 {
		t.Errorf("deleted %d rows, want only the one before the cutoff", res.RowsAffected)
	}
}

func TestSQLite_ShouldLeaveTheCallersTimeInItsOwnZone(t *testing.T) {
	t.Parallel()

	// Normalizing the bound copy must not reach back into the caller's
	// variable, which may go on to be formatted for a person.
	db := newDB(t)
	cutoff := seedProbes(t, db).In(west)

	var ids []string
	if err := db.Model(&probe{}).Where("occurred_at < ?", &cutoff).Pluck("id", &ids).Error; err != nil {
		t.Fatalf("query: %v", err)
	}
	if cutoff.Location() != west {
		t.Errorf("caller's time is now in %v, want it left in %v", cutoff.Location(), west)
	}
}

func TestSQLite_ShouldBindANilTimePointerAsNull(t *testing.T) {
	t.Parallel()

	db := newDB(t)
	seedProbes(t, db)

	// A raw statement, so the nil reaches the dialector as a bound
	// parameter instead of being handled by the plugin's update callback.
	var none *time.Time
	if err := db.Exec("UPDATE probes SET resolved_at = ? WHERE id = ?", none, "t-0h").Error; err != nil {
		t.Fatalf("update: %v", err)
	}

	var count int64
	if err := db.Model(&probe{}).Where("resolved_at IS NULL").Count(&count).Error; err != nil {
		t.Fatalf("query: %v", err)
	}
	if count != 3 {
		t.Errorf("rows with a NULL resolved_at = %d, want 3", count)
	}
}
