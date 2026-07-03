package summary

import (
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"srmt-admin/internal/lib/model/discharge"

	"github.com/xuri/excelize/v2"
)

// mockExcelGenerator captures the summary the handler hands to the Excel
// generator and returns a fresh workbook (or a canned error). Wave A's real
// generator is intentionally NOT used here — the handler depends on the
// local SummaryExcelGenerator interface only.
type mockExcelGenerator struct {
	err error

	called bool
	sum    *discharge.Summary
}

func (m *mockExcelGenerator) GenerateExcel(sum *discharge.Summary) (*excelize.File, error) {
	m.called = true
	m.sum = sum
	if m.err != nil {
		return nil, m.err
	}
	return excelize.NewFile(), nil
}

func doExportRequest(t *testing.T, m *mockGetter, g *mockExcelGenerator, query string) *httptest.ResponseRecorder {
	t.Helper()
	h := Export(slog.New(slog.DiscardHandler), m, g, testLoc)
	req := httptest.NewRequest(http.MethodGet, "/discharges/summary/export"+query, nil)
	rr := httptest.NewRecorder()
	h(rr, req)
	return rr
}

const xlsxContentType = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"

func TestExportHandler_Validation(t *testing.T) {
	cases := []struct {
		name  string
		query string
	}{
		{"missing from", "?to=2026-01-31"},
		{"missing to", "?from=2026-01-01"},
		{"bad from format", "?from=15.01.2026&to=2026-01-31"},
		{"bad to format", "?from=2026-01-01&to=2026-13-45"},
		{"from after to", "?from=2026-02-01&to=2026-01-31"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m := &mockGetter{}
			g := &mockExcelGenerator{}
			rr := doExportRequest(t, m, g, c.query)
			if rr.Code != http.StatusBadRequest {
				t.Errorf("status = %d, want 400", rr.Code)
			}
			if m.called {
				t.Error("repository was called despite invalid input")
			}
			if g.called {
				t.Error("generator was called despite invalid input")
			}
		})
	}
}

func TestExportHandler_InvalidFormat(t *testing.T) {
	m := &mockGetter{}
	g := &mockExcelGenerator{}
	rr := doExportRequest(t, m, g, "?from=2026-01-01&to=2026-01-31&format=bogus")

	if rr.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400", rr.Code)
	}
	if m.called || g.called {
		t.Error("repository/generator called despite invalid format")
	}
}

func TestExportHandler_DefaultFormatIsExcel(t *testing.T) {
	m := &mockGetter{}
	g := &mockExcelGenerator{}
	rr := doExportRequest(t, m, g, "?from=2026-01-01&to=2026-01-31")

	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body: %s)", rr.Code, rr.Body.String())
	}
	if ct := rr.Header().Get("Content-Type"); ct != xlsxContentType {
		t.Errorf("Content-Type = %q, want %q (excel branch must be the default)", ct, xlsxContentType)
	}
}

// 2024-01-01 .. 2026-06-30 spans 30 month buckets — over the 24-month cap.
func TestExportHandler_MonthCap(t *testing.T) {
	m := &mockGetter{}
	g := &mockExcelGenerator{}
	rr := doExportRequest(t, m, g, "?from=2024-01-01&to=2026-06-30")

	if rr.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 (body: %s)", rr.Code, rr.Body.String())
	}
	if !strings.Contains(rr.Body.String(), "max 24") {
		t.Errorf("body = %s, want mention of the 24-month cap", rr.Body.String())
	}
	if m.called {
		t.Error("repository was called despite over-cap period")
	}
	if g.called {
		t.Error("generator was called despite over-cap period")
	}
}

// The getter must receive granularity "month" and CALENDAR-midnight
// boundaries (toExclusive = to + 1 day), even when the request tries to
// pass a granularity of its own — the export is always monthly.
func TestExportHandler_ForcesMonthGranularity(t *testing.T) {
	for _, q := range []string{
		"?from=2026-01-15&to=2026-03-20",
		"?from=2026-01-15&to=2026-03-20&granularity=day",
	} {
		t.Run(q, func(t *testing.T) {
			m := &mockGetter{}
			g := &mockExcelGenerator{}
			rr := doExportRequest(t, m, g, q)

			if rr.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200 (body: %s)", rr.Code, rr.Body.String())
			}
			if !m.called {
				t.Fatal("repository was not called")
			}
			if m.granularity != "month" {
				t.Errorf("granularity = %q, want forced \"month\"", m.granularity)
			}
			wantFrom := time.Date(2026, 1, 15, 0, 0, 0, 0, testLoc)
			wantToEx := time.Date(2026, 3, 21, 0, 0, 0, 0, testLoc)
			if !m.from.Equal(wantFrom) {
				t.Errorf("from = %v, want %v (calendar midnight, NOT 05:00)", m.from, wantFrom)
			}
			if !m.toExclusive.Equal(wantToEx) {
				t.Errorf("toExclusive = %v, want %v (to + 1 day, midnight)", m.toExclusive, wantToEx)
			}
			if m.tz != testLoc {
				t.Errorf("tz = %v, want handler loc", m.tz)
			}
		})
	}
}

func TestExportHandler_RepoError(t *testing.T) {
	m := &mockGetter{err: errors.New("boom")}
	g := &mockExcelGenerator{}
	rr := doExportRequest(t, m, g, "?from=2026-01-01&to=2026-01-31")

	if rr.Code != http.StatusInternalServerError {
		t.Errorf("status = %d, want 500", rr.Code)
	}
	if g.called {
		t.Error("generator was called despite repository error")
	}
}

func TestExportHandler_GeneratorError(t *testing.T) {
	m := &mockGetter{}
	g := &mockExcelGenerator{err: errors.New("template broken")}
	rr := doExportRequest(t, m, g, "?from=2026-01-01&to=2026-01-31")

	if rr.Code != http.StatusInternalServerError {
		t.Errorf("status = %d, want 500", rr.Code)
	}
	if !g.called {
		t.Error("generator was not called")
	}
}

func TestExportHandler_HappyPath(t *testing.T) {
	b1 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	m := &mockGetter{rows: []discharge.SummaryRow{
		{CascadeID: i64p(1), CascadeName: strp("Чирчик"), HPPID: 10, HPPName: "ГЭС-1", BucketStart: b1, BucketSeconds: 2678400, VolumeMlnM3: 2.6784, GenerationLossKwh: 12.5},
	}}
	g := &mockExcelGenerator{}
	rr := doExportRequest(t, m, g, "?from=2026-01-01&to=2026-06-30&format=excel")

	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body: %s)", rr.Code, rr.Body.String())
	}
	if ct := rr.Header().Get("Content-Type"); ct != xlsxContentType {
		t.Errorf("Content-Type = %q, want %q", ct, xlsxContentType)
	}
	if cd := rr.Header().Get("Content-Disposition"); !strings.Contains(cd, "Холостые-сбросы-сводка-2026-01-01_2026-06-30.xlsx") {
		t.Errorf("Content-Disposition = %q, want the summary filename with from_to", cd)
	}
	if rr.Body.Len() == 0 {
		t.Error("body is empty, want xlsx bytes")
	}

	if !g.called || g.sum == nil {
		t.Fatal("generator was not called with a summary")
	}
	if g.sum.From != "2026-01-01" || g.sum.To != "2026-06-30" {
		t.Errorf("summary From/To = %q/%q, want echo of request params", g.sum.From, g.sum.To)
	}
	if g.sum.Granularity != "month" {
		t.Errorf("summary granularity = %q, want \"month\"", g.sum.Granularity)
	}
}
