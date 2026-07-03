package summary

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"srmt-admin/internal/lib/model/discharge"
)

// mockGetter records the arguments the handler passes to the repository and
// returns canned rows / error.
type mockGetter struct {
	rows []discharge.SummaryRow
	err  error

	called      bool
	from        time.Time
	toExclusive time.Time
	granularity string
	tz          *time.Location
}

func (m *mockGetter) GetDischargeSummary(ctx context.Context, from, toExclusive time.Time, granularity string, tz *time.Location) ([]discharge.SummaryRow, error) {
	m.called = true
	m.from = from
	m.toExclusive = toExclusive
	m.granularity = granularity
	m.tz = tz
	return m.rows, m.err
}

func doRequest(t *testing.T, m *mockGetter, query string) *httptest.ResponseRecorder {
	t.Helper()
	h := New(slog.New(slog.DiscardHandler), m, testLoc)
	req := httptest.NewRequest(http.MethodGet, "/discharges/summary"+query, nil)
	rr := httptest.NewRecorder()
	h(rr, req)
	return rr
}

func TestSummaryHandler_Validation(t *testing.T) {
	cases := []struct {
		name  string
		query string
	}{
		{"missing from", "?to=2026-01-31"},
		{"missing to", "?from=2026-01-01"},
		{"bad from format", "?from=15.01.2026&to=2026-01-31"},
		{"bad to format", "?from=2026-01-01&to=2026-13-45"},
		{"from after to", "?from=2026-02-01&to=2026-01-31"},
		{"granularity outside enum", "?from=2026-01-01&to=2026-01-31&granularity=week"},
		{"day granularity over 366 days", "?from=2025-01-01&to=2026-02-04&granularity=day"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m := &mockGetter{}
			rr := doRequest(t, m, c.query)
			if rr.Code != http.StatusBadRequest {
				t.Errorf("status = %d, want 400", rr.Code)
			}
			if m.called {
				t.Error("repository was called despite invalid input")
			}
		})
	}
}

// The period boundaries passed to the repo are CALENDAR midnights in loc
// (00:00), not the operational-day 05:00 cutoff; toExclusive = to + 1 day.
func TestSummaryHandler_CalendarBoundaries(t *testing.T) {
	m := &mockGetter{}
	rr := doRequest(t, m, "?from=2026-01-15&to=2026-01-20&granularity=day")

	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body: %s)", rr.Code, rr.Body.String())
	}
	if !m.called {
		t.Fatal("repository was not called")
	}
	wantFrom := time.Date(2026, 1, 15, 0, 0, 0, 0, testLoc)
	wantToEx := time.Date(2026, 1, 21, 0, 0, 0, 0, testLoc)
	if !m.from.Equal(wantFrom) {
		t.Errorf("from = %v, want %v (calendar midnight, NOT 05:00)", m.from, wantFrom)
	}
	if !m.toExclusive.Equal(wantToEx) {
		t.Errorf("toExclusive = %v, want %v (to + 1 day, midnight)", m.toExclusive, wantToEx)
	}
	if m.tz != testLoc {
		t.Errorf("tz = %v, want handler loc", m.tz)
	}
}

func TestSummaryHandler_GranularityDefaultsToMonth(t *testing.T) {
	m := &mockGetter{}
	rr := doRequest(t, m, "?from=2026-01-01&to=2026-03-31")

	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body: %s)", rr.Code, rr.Body.String())
	}
	if m.granularity != "month" {
		t.Errorf("granularity = %q, want default \"month\"", m.granularity)
	}
}

// Exactly 366 days with day granularity is still allowed (leap year).
func TestSummaryHandler_DayGuardAllowsLeapYear(t *testing.T) {
	m := &mockGetter{}
	rr := doRequest(t, m, "?from=2024-01-01&to=2024-12-31&granularity=day")

	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body: %s)", rr.Code, rr.Body.String())
	}
}

func TestSummaryHandler_RepoError(t *testing.T) {
	m := &mockGetter{err: errors.New("boom")}
	rr := doRequest(t, m, "?from=2026-01-01&to=2026-01-31")

	if rr.Code != http.StatusInternalServerError {
		t.Errorf("status = %d, want 500", rr.Code)
	}
}

func TestSummaryHandler_HappyPath(t *testing.T) {
	b1 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	m := &mockGetter{rows: []discharge.SummaryRow{
		{CascadeID: i64p(1), CascadeName: strp("Чирчик"), HPPID: 10, HPPName: "ГЭС-1", BucketStart: b1, BucketSeconds: 2678400, VolumeMlnM3: 2.6784, GenerationLossKwh: 12.5},
	}}
	rr := doRequest(t, m, "?from=2026-01-01&to=2026-01-31&granularity=month")

	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body: %s)", rr.Code, rr.Body.String())
	}
	if ct := rr.Header().Get("Content-Type"); ct != "application/json" && ct != "application/json; charset=utf-8" {
		t.Errorf("Content-Type = %q, want application/json", ct)
	}

	var s discharge.Summary
	if err := json.Unmarshal(rr.Body.Bytes(), &s); err != nil {
		t.Fatalf("response is not valid JSON: %v (body: %s)", err, rr.Body.String())
	}
	if s.From != "2026-01-01" || s.To != "2026-01-31" || s.Granularity != "month" {
		t.Errorf("echo fields = %q/%q/%q, want 2026-01-01/2026-01-31/month", s.From, s.To, s.Granularity)
	}
	if len(s.Cascades) != 1 || len(s.Cascades[0].HPPs) != 1 {
		t.Fatalf("hierarchy = %+v, want 1 cascade with 1 HPP", s.Cascades)
	}
	h := s.Cascades[0].HPPs[0]
	if len(h.Buckets) != 1 || h.Buckets[0].Period != "2026-01" {
		t.Fatalf("hpp buckets = %+v, want single 2026-01 bucket", h.Buckets)
	}
	if h.Buckets[0].VolumeMlnM3 != 2.678 {
		t.Errorf("bucket volume = %v, want 2.678", h.Buckets[0].VolumeMlnM3)
	}
	// 2.6784e6 / 2678400 = 1.0 m³/s over the January bucket.
	if h.Buckets[0].AvgFlowRateM3S != 1.0 {
		t.Errorf("bucket avg = %v, want 1.0", h.Buckets[0].AvgFlowRateM3S)
	}
	if s.GrandTotal.Total.VolumeMlnM3 != 2.678 || s.GrandTotal.Total.GenerationLossKwh != 12.5 {
		t.Errorf("grand total = %+v, want volume 2.678, loss 12.5", s.GrandTotal.Total)
	}
}

// A request that is invalid in two ways at once — malformed 'from' AND a
// granularity outside the enum — must return the granularity error, exactly
// as before the parsePeriodQuery extraction: granularity is validated before
// date parsing (pre-refactor precedence on master).
func TestSummaryHandler_ValidationPrecedence_GranularityBeforeDates(t *testing.T) {
	m := &mockGetter{}
	rr := doRequest(t, m, "?from=15.01.2026&to=2026-01-31&granularity=week")

	if rr.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rr.Code)
	}
	body := rr.Body.String()
	if !strings.Contains(body, "granularity") {
		t.Errorf("body = %s, want the granularity error message", body)
	}
	if strings.Contains(body, "date format") {
		t.Errorf("body = %s, want granularity error to win over date-format error", body)
	}
	if m.called {
		t.Error("repository was called despite invalid input")
	}
}
