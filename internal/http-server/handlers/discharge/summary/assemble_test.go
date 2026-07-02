package summary

import (
	"testing"
	"time"

	"srmt-admin/internal/lib/model/discharge"
)

// testLoc mirrors Asia/Tashkent (UTC+5, no DST) without depending on the
// system tz database.
var testLoc = time.FixedZone("Asia/Tashkent", 5*60*60)

func i64p(v int64) *int64    { return &v }
func strp(v string) *string  { return &v }

func assertMetrics(t *testing.T, label string, got discharge.SummaryMetrics, wantVol, wantAvg, wantLoss float64) {
	t.Helper()
	if got.VolumeMlnM3 != wantVol {
		t.Errorf("%s: VolumeMlnM3 = %v, want %v", label, got.VolumeMlnM3, wantVol)
	}
	if got.AvgFlowRateM3S != wantAvg {
		t.Errorf("%s: AvgFlowRateM3S = %v, want %v", label, got.AvgFlowRateM3S, wantAvg)
	}
	if got.GenerationLossMWh != wantLoss {
		t.Errorf("%s: GenerationLossMWh = %v, want %v", label, got.GenerationLossMWh, wantLoss)
	}
}

func assertPeriods(t *testing.T, label string, got []discharge.SummaryBucket, want []string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%s: len(buckets) = %d, want %d", label, len(got), len(want))
	}
	for i := range want {
		if got[i].Period != want[i] {
			t.Errorf("%s: buckets[%d].Period = %q, want %q", label, i, got[i].Period, want[i])
		}
	}
}

// Two cascades; the first has two HPPs. Cascade buckets must be the
// element-wise sum of their HPPs' buckets, the grand total the sum of
// cascades. Bucket avg = vol*1e6/bucket_seconds; total avg = ΣV*1e6/ΣSec.
func TestBuildSummary_CascadeAndGrandTotals(t *testing.T) {
	fromT := time.Date(2026, 1, 15, 0, 0, 0, 0, testLoc)
	toExclusive := time.Date(2026, 1, 17, 0, 0, 0, 0, testLoc)
	// The repo scans bucket_label as a bare timestamp — it typically arrives
	// in UTC wall time; buildSummary must format it as-is (no .In(loc)).
	b1 := time.Date(2026, 1, 15, 0, 0, 0, 0, time.UTC)
	b2 := time.Date(2026, 1, 16, 0, 0, 0, 0, time.UTC)

	rows := []discharge.SummaryRow{
		{CascadeID: i64p(1), CascadeName: strp("Чирчик"), HPPID: 10, HPPName: "ГЭС-1", BucketStart: b1, BucketSeconds: 86400, VolumeMlnM3: 0.864, GenerationLossMWh: 10.5},
		{CascadeID: i64p(1), CascadeName: strp("Чирчик"), HPPID: 10, HPPName: "ГЭС-1", BucketStart: b2, BucketSeconds: 86400, VolumeMlnM3: 0.432, GenerationLossMWh: 5.25},
		{CascadeID: i64p(1), CascadeName: strp("Чирчик"), HPPID: 11, HPPName: "ГЭС-2", BucketStart: b1, BucketSeconds: 86400, VolumeMlnM3: 1.728, GenerationLossMWh: 20},
		{CascadeID: i64p(1), CascadeName: strp("Чирчик"), HPPID: 11, HPPName: "ГЭС-2", BucketStart: b2, BucketSeconds: 86400, VolumeMlnM3: 0, GenerationLossMWh: 0},
		{CascadeID: i64p(2), CascadeName: strp("Нижне-Чирчик"), HPPID: 20, HPPName: "ГЭС-3", BucketStart: b1, BucketSeconds: 86400, VolumeMlnM3: 0.0864, GenerationLossMWh: 1},
		{CascadeID: i64p(2), CascadeName: strp("Нижне-Чирчик"), HPPID: 20, HPPName: "ГЭС-3", BucketStart: b2, BucketSeconds: 86400, VolumeMlnM3: 0, GenerationLossMWh: 0},
	}

	s := buildSummary(rows, "2026-01-15", "2026-01-16", "day", testLoc, fromT, toExclusive)

	if s.From != "2026-01-15" || s.To != "2026-01-16" || s.Granularity != "day" {
		t.Errorf("echo fields = %q/%q/%q, want 2026-01-15/2026-01-16/day", s.From, s.To, s.Granularity)
	}
	if len(s.Cascades) != 2 {
		t.Fatalf("len(Cascades) = %d, want 2", len(s.Cascades))
	}

	c1 := s.Cascades[0]
	if c1.ID != 1 || c1.Name != "Чирчик" {
		t.Errorf("cascade[0] = {%d, %q}, want {1, Чирчик}", c1.ID, c1.Name)
	}
	if len(c1.HPPs) != 2 {
		t.Fatalf("len(cascade[0].HPPs) = %d, want 2", len(c1.HPPs))
	}

	wantPeriods := []string{"2026-01-15", "2026-01-16"}

	h1 := c1.HPPs[0]
	if h1.ID != 10 || h1.Name != "ГЭС-1" {
		t.Errorf("hpp[0] = {%d, %q}, want {10, ГЭС-1}", h1.ID, h1.Name)
	}
	assertPeriods(t, "hpp1.Buckets", h1.Buckets, wantPeriods)
	assertMetrics(t, "hpp1.b1", h1.Buckets[0].SummaryMetrics, 0.864, 10.0, 10.5)
	assertMetrics(t, "hpp1.b2", h1.Buckets[1].SummaryMetrics, 0.432, 5.0, 5.25)
	assertMetrics(t, "hpp1.Total", h1.Total, 1.296, 7.5, 15.75)

	h2 := c1.HPPs[1]
	assertMetrics(t, "hpp2.b1", h2.Buckets[0].SummaryMetrics, 1.728, 20.0, 20)
	assertMetrics(t, "hpp2.b2", h2.Buckets[1].SummaryMetrics, 0, 0, 0)
	assertMetrics(t, "hpp2.Total", h2.Total, 1.728, 10.0, 20)

	// Cascade buckets = element-wise sums of the two HPPs.
	assertPeriods(t, "cascade1.Buckets", c1.Buckets, wantPeriods)
	assertMetrics(t, "cascade1.b1", c1.Buckets[0].SummaryMetrics, 2.592, 30.0, 30.5)
	assertMetrics(t, "cascade1.b2", c1.Buckets[1].SummaryMetrics, 0.432, 5.0, 5.25)
	assertMetrics(t, "cascade1.Total", c1.Total, 3.024, 17.5, 35.75)

	c2 := s.Cascades[1]
	if c2.ID != 2 || c2.Name != "Нижне-Чирчик" {
		t.Errorf("cascade[1] = {%d, %q}, want {2, Нижне-Чирчик}", c2.ID, c2.Name)
	}
	assertMetrics(t, "cascade2.b1", c2.Buckets[0].SummaryMetrics, 0.086, 1.0, 1)
	assertMetrics(t, "cascade2.Total", c2.Total, 0.086, 0.5, 1)

	// Grand total = sum over cascades.
	assertPeriods(t, "grand.Buckets", s.GrandTotal.Buckets, wantPeriods)
	assertMetrics(t, "grand.b1", s.GrandTotal.Buckets[0].SummaryMetrics, 2.678, 31.0, 31.5)
	assertMetrics(t, "grand.b2", s.GrandTotal.Buckets[1].SummaryMetrics, 0.432, 5.0, 5.25)
	assertMetrics(t, "grand.Total", s.GrandTotal.Total, 3.11, 18.0, 36.75)
}

// Buckets of unequal length: a month cut short by `from` (1 day of January)
// followed by a full 28-day February. The naive mean of bucket averages
// ((10+1)/2 = 5.5) differs from the correct duration-weighted total
// (ΣV*1e6/ΣSec = 3.2832e6/2505600 = 1.310). Guards against
// average-of-averages regressions.
func TestBuildSummary_TotalAvgIsDurationWeighted(t *testing.T) {
	fromT := time.Date(2026, 1, 31, 0, 0, 0, 0, testLoc)
	toExclusive := time.Date(2026, 3, 1, 0, 0, 0, 0, testLoc)
	bJan := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	bFeb := time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)

	rows := []discharge.SummaryRow{
		// 1 day of January covered → bucket label is still the whole month.
		{CascadeID: i64p(1), CascadeName: strp("Чирчик"), HPPID: 10, HPPName: "ГЭС-1", BucketStart: bJan, BucketSeconds: 86400, VolumeMlnM3: 0.864, GenerationLossMWh: 1.2345678},
		{CascadeID: i64p(1), CascadeName: strp("Чирчик"), HPPID: 10, HPPName: "ГЭС-1", BucketStart: bFeb, BucketSeconds: 2419200, VolumeMlnM3: 2.4192, GenerationLossMWh: 2},
	}

	s := buildSummary(rows, "2026-01-31", "2026-02-28", "month", testLoc, fromT, toExclusive)

	h := s.Cascades[0].HPPs[0]
	assertPeriods(t, "hpp.Buckets", h.Buckets, []string{"2026-01", "2026-02"})
	assertMetrics(t, "hpp.bJan", h.Buckets[0].SummaryMetrics, 0.864, 10.0, 1.235)
	assertMetrics(t, "hpp.bFeb", h.Buckets[1].SummaryMetrics, 2.419, 1.0, 2)
	// 3.2832e6 / (86400+2419200) = 1.31034... → 1.31; mean of averages is 5.5.
	assertMetrics(t, "hpp.Total", h.Total, 3.283, 1.31, 3.235)
	assertMetrics(t, "grand.Total", s.GrandTotal.Total, 3.283, 1.31, 3.235)
}

// Stations without a parent organization (CascadeID nil) fall into the
// pseudo-cascade {0, ""}.
func TestBuildSummary_NilCascadeBecomesPseudoCascade(t *testing.T) {
	fromT := time.Date(2026, 1, 15, 0, 0, 0, 0, testLoc)
	toExclusive := time.Date(2026, 1, 16, 0, 0, 0, 0, testLoc)
	b1 := time.Date(2026, 1, 15, 0, 0, 0, 0, time.UTC)

	rows := []discharge.SummaryRow{
		{CascadeID: nil, CascadeName: nil, HPPID: 42, HPPName: "Одиночная ГЭС", BucketStart: b1, BucketSeconds: 86400, VolumeMlnM3: 0.864, GenerationLossMWh: 3},
	}

	s := buildSummary(rows, "2026-01-15", "2026-01-15", "day", testLoc, fromT, toExclusive)

	if len(s.Cascades) != 1 {
		t.Fatalf("len(Cascades) = %d, want 1", len(s.Cascades))
	}
	c := s.Cascades[0]
	if c.ID != 0 || c.Name != "" {
		t.Errorf("pseudo-cascade = {%d, %q}, want {0, \"\"}", c.ID, c.Name)
	}
	if len(c.HPPs) != 1 || c.HPPs[0].ID != 42 {
		t.Fatalf("HPPs = %+v, want single HPP 42", c.HPPs)
	}
	assertMetrics(t, "pseudo.Total", c.Total, 0.864, 10.0, 3)
}

// No rows at all: Cascades must be an empty non-nil slice (JSON `[]`, not
// `null`) and the grand total must still carry the full zeroed bucket axis
// generated from the requested period.
func TestBuildSummary_EmptyRows(t *testing.T) {
	fromT := time.Date(2025, 6, 1, 0, 0, 0, 0, testLoc)
	toExclusive := time.Date(2026, 7, 1, 0, 0, 0, 0, testLoc)

	s := buildSummary(nil, "2025-06-01", "2026-06-30", "year", testLoc, fromT, toExclusive)

	if s.Cascades == nil {
		t.Fatal("Cascades is nil, want empty slice (renders as [] in JSON)")
	}
	if len(s.Cascades) != 0 {
		t.Fatalf("len(Cascades) = %d, want 0", len(s.Cascades))
	}
	assertPeriods(t, "grand.Buckets", s.GrandTotal.Buckets, []string{"2025", "2026"})
	assertMetrics(t, "grand.b2025", s.GrandTotal.Buckets[0].SummaryMetrics, 0, 0, 0)
	assertMetrics(t, "grand.b2026", s.GrandTotal.Buckets[1].SummaryMetrics, 0, 0, 0)
	assertMetrics(t, "grand.Total", s.GrandTotal.Total, 0, 0, 0)
}

func TestFormatPeriod(t *testing.T) {
	ts := time.Date(2026, 1, 15, 0, 0, 0, 0, time.UTC)
	cases := []struct {
		granularity string
		want        string
	}{
		{"day", "2026-01-15"},
		{"month", "2026-01"},
		{"year", "2026"},
	}
	for _, c := range cases {
		if got := formatPeriod(ts, c.granularity); got != c.want {
			t.Errorf("formatPeriod(%s) = %q, want %q", c.granularity, got, c.want)
		}
	}
}

// All metrics are rounded to 3 decimals on final assembly only: totals are
// computed from raw sums, not from already-rounded bucket values.
func TestBuildSummary_RoundingFromRawSums(t *testing.T) {
	fromT := time.Date(2026, 1, 15, 0, 0, 0, 0, testLoc)
	toExclusive := time.Date(2026, 1, 17, 0, 0, 0, 0, testLoc)
	b1 := time.Date(2026, 1, 15, 0, 0, 0, 0, time.UTC)
	b2 := time.Date(2026, 1, 16, 0, 0, 0, 0, time.UTC)

	rows := []discharge.SummaryRow{
		{CascadeID: i64p(1), CascadeName: strp("К"), HPPID: 10, HPPName: "Г", BucketStart: b1, BucketSeconds: 86400, VolumeMlnM3: 0.0004, GenerationLossMWh: 0.0004},
		{CascadeID: i64p(1), CascadeName: strp("К"), HPPID: 10, HPPName: "Г", BucketStart: b2, BucketSeconds: 86400, VolumeMlnM3: 0.0004, GenerationLossMWh: 0.0004},
	}

	s := buildSummary(rows, "2026-01-15", "2026-01-16", "day", testLoc, fromT, toExclusive)

	h := s.Cascades[0].HPPs[0]
	// Each bucket rounds to zero…
	assertMetrics(t, "hpp.b1", h.Buckets[0].SummaryMetrics, 0, 0.005, 0)
	// …but the total is rounded from the raw sum: 0.0008 → 0.001.
	assertMetrics(t, "hpp.Total", h.Total, 0.001, 0.005, 0.001)
	assertMetrics(t, "grand.Total", s.GrandTotal.Total, 0.001, 0.005, 0.001)
}
