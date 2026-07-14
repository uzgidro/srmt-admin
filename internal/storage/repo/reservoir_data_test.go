package repo

import (
	"strings"
	"testing"
)

// Structural tests for fillEmptyReservoirDataQuery. Behaviour against a real
// DB lives in the dev smoke loop; here we lock in the SQL invariants the
// autofill service depends on, so an accidental edit surfaces in CI.
//
// Contract: fill-only-empty. The query writes income/release/level/volume but
// on conflict overwrites a column ONLY when the existing value is NULL or 0 —
// operator-entered data must never be clobbered. It must NOT touch
// total_income_volume* (the running inflow the DB computes itself; writing it
// would create a new base anchor and shift the cumulative sum retroactively).

func TestFillEmptyReservoirDataQuery_WritesRawDailyColumns(t *testing.T) {
	q := fillEmptyReservoirDataQuery()

	for _, col := range []string{"income_m3_s", "release_m3_s", "level_m", "volume_mln_m3"} {
		if !strings.Contains(q, col) {
			t.Errorf("query must write column %q:\n%s", col, q)
		}
	}
}

func TestFillEmptyReservoirDataQuery_NeverTouchesTotalIncomeVolume(t *testing.T) {
	q := fillEmptyReservoirDataQuery()

	// Writing total_income_volume* would create a new base anchor and move the
	// cumulative inflow sum retroactively — the whole reason the service leaves
	// the running total to the DB. This must stay out of the query entirely.
	if strings.Contains(q, "total_income_volume") {
		t.Errorf("query must NOT reference total_income_volume*; it would shift the base anchor:\n%s", q)
	}
}

func TestFillEmptyReservoirDataQuery_FillsOnlyWhenEmpty(t *testing.T) {
	q := fillEmptyReservoirDataQuery()

	// Each raw column's DO UPDATE must be guarded so it only overwrites when the
	// current value is NULL or 0. Assert the guard exists for every column.
	for _, col := range []string{"income_m3_s", "release_m3_s", "level_m", "volume_mln_m3"} {
		guard := "reservoir_data." + col + " IS NULL OR reservoir_data." + col + " = 0"
		if !strings.Contains(q, guard) {
			t.Errorf("query must guard %q with `%s` so operator data is not clobbered:\n%s", col, guard, q)
		}
	}
}

func TestFillEmptyReservoirDataQuery_UpsertsOnOrgDate(t *testing.T) {
	q := fillEmptyReservoirDataQuery()

	if !strings.Contains(q, "ON CONFLICT (organization_id, date)") {
		t.Errorf("query must upsert on (organization_id, date):\n%s", q)
	}
}
