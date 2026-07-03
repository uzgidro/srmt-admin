package repo

import (
	"context"
	"strings"
	"testing"
	"time"
)

// Structural tests for dischargeSummaryQuery. Behavior against a real DB is
// exercised in the dev smoke loop; here we pin the SQL invariants the
// summary handler depends on so accidental edits surface in CI.

// Buckets must be generated in local (Asia/Tashkent) time: convert to local
// via AT TIME ZONE, date_trunc there, generate_series over local timestamps,
// then convert back. date_trunc over raw timestamptz would cut buckets at
// UTC midnight, shifting every day boundary by 5 hours.
func TestDischargeSummaryQuery_BucketsInLocalTime(t *testing.T) {
	q := dischargeSummaryQuery()

	for _, want := range []string{"generate_series", "date_trunc(", "AT TIME ZONE"} {
		if !strings.Contains(q, want) {
			t.Errorf("query missing %q (local-time bucketing):\n%s", want, q)
		}
	}
}

// Discharges crossing the period edges must contribute only their in-period
// part, and ongoing discharges (end_time NULL) must be counted up to NOW():
// GREATEST clips the start, LEAST(COALESCE(d.end_time, NOW()), ...) clips
// the end.
func TestDischargeSummaryQuery_ClipsToPeriod(t *testing.T) {
	q := dischargeSummaryQuery()

	if !strings.Contains(q, "GREATEST(") {
		t.Errorf("query missing GREATEST( — start of overlap is not clipped:\n%s", q)
	}
	if !strings.Contains(q, "LEAST(COALESCE(d.end_time, NOW())") {
		t.Errorf("query missing `LEAST(COALESCE(d.end_time, NOW())` — end of overlap is not clipped / ongoing not handled:\n%s", q)
	}
}

// A future-dated ongoing discharge (start_time > NOW(), end_time NULL —
// possible via the backdate endpoint) passes the bucket join condition for
// a month/year bucket that covers both NOW() and start_time, but its raw
// overlap LEAST(NOW(), bucket_end) - GREATEST(start_time, bucket_start) is
// negative. Without the clamp the volume would go negative.
func TestDischargeSummaryQuery_ClampsNegativeOverlap(t *testing.T) {
	q := dischargeSummaryQuery()

	if !strings.Contains(q, "GREATEST(0,") {
		t.Errorf("query missing `GREATEST(0,` clamp — future-dated ongoing discharge would produce negative overlap:\n%s", q)
	}
}

// Generation loss comes only from shutdowns.generation_loss_kwh linked 1:1
// via the UNIQUE idle_discharge_id column. LEFT JOIN: a discharge without a
// linked shutdown still contributes its volume.
func TestDischargeSummaryQuery_JoinsShutdownLoss(t *testing.T) {
	q := dischargeSummaryQuery()

	if !strings.Contains(q, "LEFT JOIN shutdowns sh ON sh.idle_discharge_id = d.id") {
		t.Errorf("query missing `LEFT JOIN shutdowns sh ON sh.idle_discharge_id = d.id`:\n%s", q)
	}
}

// The result is a dense grid: every station registered in ges_config CROSS
// JOINed with every bucket of the period, zeros included. Stations must come
// from ges_config (the report registry), not from whatever happens to have
// discharges.
func TestDischargeSummaryQuery_DenseGridFromGesConfig(t *testing.T) {
	q := dischargeSummaryQuery()

	if !strings.Contains(q, "CROSS JOIN") {
		t.Errorf("query missing CROSS JOIN — grid is not dense (stations × buckets):\n%s", q)
	}
	if !strings.Contains(q, "FROM ges_config") {
		t.Errorf("query missing `FROM ges_config` — station set must come from the registry:\n%s", q)
	}
}

// v_idle_water_discharges_with_volume computes each discharge's volume as a
// whole — useless for per-bucket proportional splitting and easy to reach
// for by mistake. The summary query must compute overlap volumes itself.
func TestDischargeSummaryQuery_DoesNotUseVolumeView(t *testing.T) {
	q := dischargeSummaryQuery()

	if strings.Contains(q, "v_idle_water_discharges_with_volume") {
		t.Errorf("query must not use v_idle_water_discharges_with_volume (whole-discharge volume, no bucket split):\n%s", q)
	}
}

// OVERLAPS is a reserved SQL operator ((a,b) OVERLAPS (c,d)), so a bare CTE
// named `overlaps` is a syntax error (42601) at execution — which structural
// substring tests can't catch on their own. The CTE must be `bucket_overlaps`.
// This regression pin caught the original 500 on the live DB.
func TestDischargeSummaryQuery_CTENotNamedOverlaps(t *testing.T) {
	q := dischargeSummaryQuery()

	// Whitespace before the CTE name distinguishes a bare `overlaps` from
	// `bucket_overlaps` (which legitimately ends in "overlaps").
	if strings.Contains(q, " overlaps AS (") || strings.Contains(q, "\noverlaps AS (") {
		t.Errorf("CTE named `overlaps AS (` — OVERLAPS is reserved, use bucket_overlaps:\n%s", q)
	}
	if !strings.Contains(q, "bucket_overlaps AS (") {
		t.Errorf("query missing `bucket_overlaps AS (` — the overlap CTE:\n%s", q)
	}
}

// Granularity is whitelisted in Go BEFORE any db access: an unknown value
// returns an error without touching r.db. The &Repo{} here has a nil db —
// if the method reaches the db first, this test panics instead of failing.
func TestGetDischargeSummary_RejectsUnknownGranularity(t *testing.T) {
	loc, err := time.LoadLocation("Asia/Tashkent")
	if err != nil {
		t.Fatalf("load location: %v", err)
	}

	from := time.Date(2026, 1, 1, 0, 0, 0, 0, loc)
	to := time.Date(2026, 2, 1, 0, 0, 0, 0, loc)

	rows, err := (&Repo{}).GetDischargeSummary(context.Background(), from, to, "week", loc)
	if err == nil {
		t.Fatalf("expected error for granularity %q, got rows=%v", "week", rows)
	}
	if rows != nil {
		t.Errorf("expected nil rows on whitelist rejection, got %v", rows)
	}
}
