package dischargesummary

import (
	"bytes"
	"math"
	"strconv"
	"strings"
	"testing"

	"srmt-admin/internal/lib/model/discharge"

	"github.com/xuri/excelize/v2"
)

// sheetUnits pins the per-sheet header unit suffix. Quvvat deliberately has
// no trailing comma — the template's seed header carries a stray one that
// the generator must overwrite.
var sheetUnits = map[string]string{
	"Hajm":   "млн.м3",
	"Oqim":   "м3/с",
	"Quvvat": "тыс.кВт*ч",
}

var allSheets = []string{"Hajm", "Oqim", "Quvvat"}

func metrics(vol, flow, loss float64) discharge.SummaryMetrics {
	return discharge.SummaryMetrics{VolumeMlnM3: vol, AvgFlowRateM3S: flow, GenerationLossKwh: loss}
}

func bucket(period string, vol, flow, loss float64) discharge.SummaryBucket {
	return discharge.SummaryBucket{Period: period, SummaryMetrics: metrics(vol, flow, loss)}
}

// fixtureSummary builds a 2-cascade / 3-HPP / 3-month summary with distinct
// hand-computable values.
//
// Expected layout (identical on all 3 sheets):
//
//	row 3: grand total
//	row 4: cascade "Чирчик"        (1.)
//	row 5:   HPP "Чарвак ГЭС"      (1.1)
//	row 6:   HPP "Ходжикент ГЭС"   (1.2)
//	row 7: cascade "Нижне-Чирчик"  (2.)
//	row 8:   HPP "Газалкент ГЭС"   (2.1)
//
// Every Total.AvgFlowRateM3S deliberately differs from the sum of the level's
// month averages: the period average is duration-weighted, so an
// implementation that sums month values into the Oqim Хаммаси column (or
// writes a SUM formula there) must fail the tests.
func fixtureSummary() *discharge.Summary {
	return &discharge.Summary{
		From:        "2026-01-01",
		To:          "2026-03-31",
		Granularity: "month",
		Cascades: []discharge.CascadeSummary{
			{
				ID:   1,
				Name: "Чирчик",
				Buckets: []discharge.SummaryBucket{
					bucket("2026-01", 2.0, 11.3, 1600),
					bucket("2026-02", 3.0, 22.6, 2700),
					bucket("2026-03", 5.0, 33.9, 10166.666),
				},
				Total: metrics(10.0, 17.234, 14466.666),
				HPPs: []discharge.HPPSummary{
					{
						ID:   11,
						Name: "Чарвак ГЭС",
						Buckets: []discharge.SummaryBucket{
							bucket("2026-01", 1.5, 10.2, 1500),
							bucket("2026-02", 2.25, 20.4, 2500),
							bucket("2026-03", 3.75, 30.6, 3500),
						},
						// Flow total 15.111 != 10.2+20.4+30.6 = 61.2 on purpose.
						Total: metrics(7.5, 15.111, 7500),
					},
					{
						ID:   12,
						Name: "Ходжикент ГЭС",
						Buckets: []discharge.SummaryBucket{
							bucket("2026-01", 0.5, 1.1, 100),
							bucket("2026-02", 0.75, 2.2, 200),
							// 6666.666 kWh → 6.666666 тыс.кВт*ч → re-rounded 6.667.
							bucket("2026-03", 1.25, 3.3, 6666.666),
						},
						Total: metrics(2.5, 2.123, 6966.666),
					},
				},
			},
			{
				ID:   2,
				Name: "Нижне-Чирчик",
				Buckets: []discharge.SummaryBucket{
					bucket("2026-01", 4.0, 40.5, 4000),
					bucket("2026-02", 5.0, 50.5, 5000),
					bucket("2026-03", 6.0, 60.5, 6000),
				},
				Total: metrics(15.0, 50.499, 15000),
				HPPs: []discharge.HPPSummary{
					{
						ID:   21,
						Name: "Газалкент ГЭС",
						Buckets: []discharge.SummaryBucket{
							bucket("2026-01", 4.0, 40.5, 4000),
							bucket("2026-02", 5.0, 50.5, 5000),
							bucket("2026-03", 6.0, 60.5, 6000),
						},
						Total: metrics(15.0, 50.499, 15000),
					},
				},
			},
		},
		GrandTotal: discharge.SummaryGrandTotal{
			Buckets: []discharge.SummaryBucket{
				bucket("2026-01", 6.0, 51.8, 5600),
				bucket("2026-02", 8.0, 73.1, 7700),
				bucket("2026-03", 11.0, 94.4, 16166.666),
			},
			// Flow total 33.333 != 51.8+73.1+94.4 = 219.3 on purpose.
			Total: metrics(25.0, 33.333, 29466.666),
		},
	}
}

func generate(t *testing.T, sum *discharge.Summary) *excelize.File {
	t.Helper()
	f, err := New("").GenerateExcel(sum)
	if err != nil {
		t.Fatalf("GenerateExcel: %v", err)
	}
	t.Cleanup(func() { _ = f.Close() })
	return f
}

func cellValue(t *testing.T, f *excelize.File, sheet, cell string) string {
	t.Helper()
	v, err := f.GetCellValue(sheet, cell)
	if err != nil {
		t.Fatalf("GetCellValue %s!%s: %v", sheet, cell, err)
	}
	return v
}

func cellFormula(t *testing.T, f *excelize.File, sheet, cell string) string {
	t.Helper()
	v, err := f.GetCellFormula(sheet, cell)
	if err != nil {
		t.Fatalf("GetCellFormula %s!%s: %v", sheet, cell, err)
	}
	return v
}

// expectFloat asserts on the RAW cell value (unformatted): the template's
// "0.00" number format would otherwise pad/truncate decimals and couple the
// test to presentation.
func expectFloat(t *testing.T, f *excelize.File, sheet, cell string, want float64) {
	t.Helper()
	raw, err := f.GetCellValue(sheet, cell, excelize.Options{RawCellValue: true})
	if err != nil {
		t.Fatalf("GetCellValue(raw) %s!%s: %v", sheet, cell, err)
	}
	got, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		t.Fatalf("%s!%s: want numeric %v, got non-numeric %q", sheet, cell, want, raw)
	}
	if math.Abs(got-want) > 1e-9 {
		t.Errorf("%s!%s: want %v, got %v", sheet, cell, want, got)
	}
}

func expectString(t *testing.T, f *excelize.File, sheet, cell, want string) {
	t.Helper()
	if got := cellValue(t, f, sheet, cell); got != want {
		t.Errorf("%s!%s: want %q, got %q", sheet, cell, want, got)
	}
}

func mergeSet(t *testing.T, f *excelize.File, sheet string) map[string]bool {
	t.Helper()
	merges, err := f.GetMergeCells(sheet)
	if err != nil {
		t.Fatalf("GetMergeCells %s: %v", sheet, err)
	}
	have := make(map[string]bool, len(merges))
	for _, m := range merges {
		have[m.GetStartAxis()+":"+m.GetEndAxis()] = true
	}
	return have
}

func printArea(t *testing.T, f *excelize.File, sheet string) string {
	t.Helper()
	for _, dn := range f.GetDefinedName() {
		if dn.Name == "_xlnm.Print_Area" && dn.Scope == sheet {
			return dn.RefersTo
		}
	}
	t.Fatalf("no sheet-scoped Print_Area for %s; defined names: %+v", sheet, f.GetDefinedName())
	return ""
}

func TestGenerateExcel_SheetNames(t *testing.T) {
	f := generate(t, fixtureSummary())
	got := f.GetSheetList()
	if len(got) != len(allSheets) {
		t.Fatalf("sheet list: want %v, got %v", allSheets, got)
	}
	for i, want := range allSheets {
		if got[i] != want {
			t.Errorf("sheet %d: want %q, got %q", i, want, got[i])
		}
	}
}

func TestGenerateExcel_TitleNumberReplaced(t *testing.T) {
	f := generate(t, fixtureSummary())
	for _, sheet := range allSheets {
		title := cellValue(t, f, sheet, "A1")
		if !strings.Contains(title, "3 ойлик") {
			t.Errorf("%s!A1: want month count substituted (\"3 ойлик\"), got %q", sheet, title)
		}
		if strings.Contains(title, "NUMBER") {
			t.Errorf("%s!A1: NUMBER placeholder survived: %q", sheet, title)
		}
	}
}

func TestGenerateExcel_MonthHeaders(t *testing.T) {
	f := generate(t, fixtureSummary())
	for sheet, unit := range sheetUnits {
		expectString(t, f, sheet, "C2", "Январь, "+unit)
		expectString(t, f, sheet, "D2", "Февраль, "+unit)
		expectString(t, f, sheet, "E2", "Март, "+unit)
		expectString(t, f, sheet, "F2", "Хаммаси")
	}
}

// TestGenerateExcel_MonthHeadersCrossYear: From/To span two years → every
// month header carries its year.
func TestGenerateExcel_MonthHeadersCrossYear(t *testing.T) {
	sum := &discharge.Summary{
		From: "2025-12-01", To: "2026-01-31", Granularity: "month",
		Cascades: []discharge.CascadeSummary{{
			ID: 1, Name: "Чирчик",
			Buckets: []discharge.SummaryBucket{bucket("2025-12", 1, 1, 100), bucket("2026-01", 2, 2, 200)},
			Total:   metrics(3, 1.4, 300),
			HPPs: []discharge.HPPSummary{{
				ID: 11, Name: "Чарвак ГЭС",
				Buckets: []discharge.SummaryBucket{bucket("2025-12", 1, 1, 100), bucket("2026-01", 2, 2, 200)},
				Total:   metrics(3, 1.4, 300),
			}},
		}},
		GrandTotal: discharge.SummaryGrandTotal{
			Buckets: []discharge.SummaryBucket{bucket("2025-12", 1, 1, 100), bucket("2026-01", 2, 2, 200)},
			Total:   metrics(3, 1.4, 300),
		},
	}
	f := generate(t, sum)
	expectString(t, f, "Hajm", "C2", "Декабрь 2025, млн.м3")
	expectString(t, f, "Hajm", "D2", "Январь 2026, млн.м3")
	expectString(t, f, "Hajm", "E2", "Хаммаси")
}

func TestGenerateExcel_RowLayoutAndNumbering(t *testing.T) {
	f := generate(t, fixtureSummary())
	for _, sheet := range allSheets {
		expectString(t, f, sheet, "A3", "Жами Жамият ГЭСлари бўйича")
		expectString(t, f, sheet, "A4", "1.")
		expectString(t, f, sheet, "B4", "Чирчик")
		expectString(t, f, sheet, "A5", "1.1")
		expectString(t, f, sheet, "B5", "Чарвак ГЭС")
		expectString(t, f, sheet, "A6", "1.2")
		expectString(t, f, sheet, "B6", "Ходжикент ГЭС")
		expectString(t, f, sheet, "A7", "2.")
		expectString(t, f, sheet, "B7", "Нижне-Чирчик")
		expectString(t, f, sheet, "A8", "2.1")
		expectString(t, f, sheet, "B8", "Газалкент ГЭС")
	}
}

func TestGenerateExcel_HPPMonthValues(t *testing.T) {
	f := generate(t, fixtureSummary())

	// Hajm: VolumeMlnM3 as-is.
	expectFloat(t, f, "Hajm", "C5", 1.5)
	expectFloat(t, f, "Hajm", "D5", 2.25)
	expectFloat(t, f, "Hajm", "E5", 3.75)
	expectFloat(t, f, "Hajm", "C6", 0.5)
	expectFloat(t, f, "Hajm", "D6", 0.75)
	expectFloat(t, f, "Hajm", "E6", 1.25)
	expectFloat(t, f, "Hajm", "C8", 4.0)
	expectFloat(t, f, "Hajm", "D8", 5.0)
	expectFloat(t, f, "Hajm", "E8", 6.0)

	// Oqim: AvgFlowRateM3S as-is.
	expectFloat(t, f, "Oqim", "C5", 10.2)
	expectFloat(t, f, "Oqim", "D5", 20.4)
	expectFloat(t, f, "Oqim", "E5", 30.6)
	expectFloat(t, f, "Oqim", "C6", 1.1)
	expectFloat(t, f, "Oqim", "C8", 40.5)

	// Quvvat: GenerationLossKwh / 1000, re-rounded to 3 decimals.
	expectFloat(t, f, "Quvvat", "C5", 1.5)   // 1500 kWh
	expectFloat(t, f, "Quvvat", "D5", 2.5)   // 2500 kWh
	expectFloat(t, f, "Quvvat", "E5", 3.5)   // 3500 kWh
	expectFloat(t, f, "Quvvat", "C6", 0.1)   // 100 kWh
	expectFloat(t, f, "Quvvat", "D6", 0.2)   // 200 kWh
	expectFloat(t, f, "Quvvat", "E6", 6.667) // 6666.666 kWh → 6.666666 → 6.667
	expectFloat(t, f, "Quvvat", "C8", 4.0)
	expectFloat(t, f, "Quvvat", "D8", 5.0)
	expectFloat(t, f, "Quvvat", "E8", 6.0)

	// HPP month cells are values, not formulas.
	for _, sheet := range allSheets {
		for _, cell := range []string{"C5", "D8"} {
			if fx := cellFormula(t, f, sheet, cell); fx != "" {
				t.Errorf("%s!%s: HPP month cell must be a value, got formula %q", sheet, cell, fx)
			}
		}
	}
}

func TestGenerateExcel_CascadeAndGrandFormulas(t *testing.T) {
	f := generate(t, fixtureSummary())
	for _, sheet := range allSheets {
		// Cascade rows: SUM over their own HPP rows, per month column.
		if fx := cellFormula(t, f, sheet, "C4"); !strings.Contains(fx, "SUM(C5:C6)") {
			t.Errorf("%s!C4: want SUM(C5:C6), got %q", sheet, fx)
		}
		if fx := cellFormula(t, f, sheet, "D4"); !strings.Contains(fx, "SUM(D5:D6)") {
			t.Errorf("%s!D4: want SUM(D5:D6), got %q", sheet, fx)
		}
		if fx := cellFormula(t, f, sheet, "E4"); !strings.Contains(fx, "SUM(E5:E6)") {
			t.Errorf("%s!E4: want SUM(E5:E6), got %q", sheet, fx)
		}
		if fx := cellFormula(t, f, sheet, "C7"); !strings.Contains(fx, "SUM(C8:C8)") {
			t.Errorf("%s!C7: want SUM(C8:C8), got %q", sheet, fx)
		}
		// A cloned cascade row must NOT keep the seed's verbatim SUM(C5:C5).
		if fx := cellFormula(t, f, sheet, "C7"); strings.Contains(fx, "SUM(C5:C5)") {
			t.Errorf("%s!C7: still carries the seed formula (DuplicateRowTo verbatim copy not rewritten): %q", sheet, fx)
		}

		// Grand row 3: explicit sum of the cascade rows.
		for _, col := range []string{"C", "D", "E"} {
			fx := cellFormula(t, f, sheet, col+"3")
			if !strings.Contains(fx, col+"4") || !strings.Contains(fx, col+"7") {
				t.Errorf("%s!%s3: want references to %s4 and %s7, got %q", sheet, col, col, col, fx)
			}
		}
	}
}

func TestGenerateExcel_TotalColumn(t *testing.T) {
	f := generate(t, fixtureSummary())

	// Hajm and Quvvat: Хаммаси is a per-row SUM over the month columns,
	// including grand row 3.
	for _, sheet := range []string{"Hajm", "Quvvat"} {
		for _, row := range []int{3, 4, 5, 6, 7, 8} {
			cell := "F" + strconv.Itoa(row)
			want := "SUM(C" + strconv.Itoa(row) + ":E" + strconv.Itoa(row) + ")"
			if fx := cellFormula(t, f, sheet, cell); !strings.Contains(fx, want) {
				t.Errorf("%s!%s: want %s, got %q", sheet, cell, want, fx)
			}
		}
	}

	// Oqim: Хаммаси is a VALUE from the level's Total (duration-weighted
	// period average) — never a sum of month averages, never a formula.
	oqimTotals := map[string]float64{
		"F3": 33.333, // grand
		"F4": 17.234, // cascade Чирчик
		"F5": 15.111, // HPP Чарвак
		"F6": 2.123,  // HPP Ходжикент
		"F7": 50.499, // cascade Нижне-Чирчик
		"F8": 50.499, // HPP Газалкент
	}
	for cell, want := range oqimTotals {
		if fx := cellFormula(t, f, "Oqim", cell); fx != "" {
			t.Errorf("Oqim!%s: must be a plain value, got formula %q", cell, fx)
		}
		expectFloat(t, f, "Oqim", cell, want)
	}
}

func TestGenerateExcel_Merges(t *testing.T) {
	f := generate(t, fixtureSummary())
	for _, sheet := range allSheets {
		have := mergeSet(t, f, sheet)
		if !have["A1:F1"] {
			t.Errorf("%s: title merge A1:F1 missing; merges: %v", sheet, have)
		}
		if !have["A3:B3"] {
			t.Errorf("%s: grand label merge A3:B3 missing; merges: %v", sheet, have)
		}
	}
}

func TestGenerateExcel_PrintArea(t *testing.T) {
	f := generate(t, fixtureSummary())
	for _, sheet := range allSheets {
		got := printArea(t, f, sheet)
		if !strings.Contains(got, "$A$1:$F$8") {
			t.Errorf("%s: Print_Area want $A$1:$F$8, got %q", sheet, got)
		}
	}
}

// TestGenerateExcel_PageLayout: every sheet is set up to print landscape,
// fit-to-width on one horizontal page (so all month columns + Хаммаси stay
// on one page instead of spilling onto a second), with the vertical left
// unconstrained. This drives both the xlsx printout and the LibreOffice PDF.
func TestGenerateExcel_PageLayout(t *testing.T) {
	f := generate(t, fixtureSummary())
	for _, sheet := range allSheets {
		layout, err := f.GetPageLayout(sheet)
		if err != nil {
			t.Fatalf("%s: GetPageLayout: %v", sheet, err)
		}
		if layout.Orientation == nil || *layout.Orientation != "landscape" {
			t.Errorf("%s: orientation = %q, want landscape", sheet, deref(layout.Orientation))
		}
		if layout.FitToWidth == nil || *layout.FitToWidth != 1 {
			t.Errorf("%s: FitToWidth = %v, want 1", sheet, layout.FitToWidth)
		}
		if layout.FitToHeight == nil || *layout.FitToHeight != 0 {
			t.Errorf("%s: FitToHeight = %v, want 0", sheet, layout.FitToHeight)
		}

		props, err := f.GetSheetProps(sheet)
		if err != nil {
			t.Fatalf("%s: GetSheetProps: %v", sheet, err)
		}
		if props.FitToPage == nil || !*props.FitToPage {
			t.Errorf("%s: FitToPage not true (fit-to-width needs it)", sheet)
		}
	}
}

func deref(s *string) string {
	if s == nil {
		return "<nil>"
	}
	return *s
}

// TestGenerateExcel_EmptySummary: zero cascades → both seed rows removed,
// grand month cells hold plain 0 values (no dangling formulas).
func TestGenerateExcel_EmptySummary(t *testing.T) {
	sum := &discharge.Summary{
		From: "2026-01-01", To: "2026-03-31", Granularity: "month",
		GrandTotal: discharge.SummaryGrandTotal{
			Buckets: []discharge.SummaryBucket{
				bucket("2026-01", 0, 0, 0),
				bucket("2026-02", 0, 0, 0),
				bucket("2026-03", 0, 0, 0),
			},
		},
	}
	f := generate(t, sum)
	for _, sheet := range allSheets {
		// Seed rows are gone: nothing below the grand row.
		expectString(t, f, sheet, "A4", "")
		expectString(t, f, sheet, "A5", "")

		// Grand month cells: plain zero values.
		for _, cell := range []string{"C3", "D3", "E3"} {
			if fx := cellFormula(t, f, sheet, cell); fx != "" {
				t.Errorf("%s!%s: want plain 0 (no cascades to reference), got formula %q", sheet, cell, fx)
			}
			expectFloat(t, f, sheet, cell, 0)
		}

		if got := printArea(t, f, sheet); !strings.Contains(got, "$A$1:$F$3") {
			t.Errorf("%s: Print_Area want $A$1:$F$3, got %q", sheet, got)
		}
		if have := mergeSet(t, f, sheet); !have["A1:F1"] {
			t.Errorf("%s: title merge A1:F1 missing; merges: %v", sheet, have)
		}
		title := cellValue(t, f, sheet, "A1")
		if strings.Contains(title, "NUMBER") {
			t.Errorf("%s!A1: NUMBER placeholder survived: %q", sheet, title)
		}
	}
	// Oqim grand Хаммаси: value 0, no formula.
	if fx := cellFormula(t, f, "Oqim", "F3"); fx != "" {
		t.Errorf("Oqim!F3: want plain value, got formula %q", fx)
	}
	expectFloat(t, f, "Oqim", "F3", 0)
}

// TestGenerateExcel_SingleMonth: M=1 → no column insertion; C2 still
// rewritten (period may not be January of the template), Хаммаси stays in D.
func TestGenerateExcel_SingleMonth(t *testing.T) {
	sum := &discharge.Summary{
		From: "2026-05-01", To: "2026-05-31", Granularity: "month",
		Cascades: []discharge.CascadeSummary{{
			ID: 1, Name: "Чирчик",
			Buckets: []discharge.SummaryBucket{bucket("2026-05", 1.5, 10.2, 1500)},
			Total:   metrics(1.5, 10.2, 1500),
			HPPs: []discharge.HPPSummary{{
				ID: 11, Name: "Чарвак ГЭС",
				Buckets: []discharge.SummaryBucket{bucket("2026-05", 1.5, 10.2, 1500)},
				Total:   metrics(1.5, 10.2, 1500),
			}},
		}},
		GrandTotal: discharge.SummaryGrandTotal{
			Buckets: []discharge.SummaryBucket{bucket("2026-05", 1.5, 10.2, 1500)},
			Total:   metrics(1.5, 10.2, 1500),
		},
	}
	f := generate(t, sum)

	for sheet, unit := range sheetUnits {
		expectString(t, f, sheet, "C2", "Май, "+unit)
		expectString(t, f, sheet, "D2", "Хаммаси")
	}
	expectString(t, f, "Hajm", "A4", "1.")
	expectString(t, f, "Hajm", "A5", "1.1")
	expectFloat(t, f, "Hajm", "C5", 1.5)
	expectFloat(t, f, "Quvvat", "C5", 1.5)

	if fx := cellFormula(t, f, "Hajm", "C4"); !strings.Contains(fx, "SUM(C5:C5)") {
		t.Errorf("Hajm!C4: want SUM(C5:C5), got %q", fx)
	}
	if fx := cellFormula(t, f, "Hajm", "C3"); !strings.Contains(fx, "C4") {
		t.Errorf("Hajm!C3: want reference to C4, got %q", fx)
	}
	if fx := cellFormula(t, f, "Hajm", "D4"); !strings.Contains(fx, "SUM(C4:C4)") {
		t.Errorf("Hajm!D4: want SUM(C4:C4), got %q", fx)
	}
	// Oqim Хаммаси: value, no formula, even with a single month.
	if fx := cellFormula(t, f, "Oqim", "D5"); fx != "" {
		t.Errorf("Oqim!D5: want plain value, got formula %q", fx)
	}
	expectFloat(t, f, "Oqim", "D5", 10.2)

	for _, sheet := range allSheets {
		if have := mergeSet(t, f, sheet); !have["A1:D1"] {
			t.Errorf("%s: title merge A1:D1 missing; merges: %v", sheet, have)
		}
		if got := printArea(t, f, sheet); !strings.Contains(got, "$A$1:$D$5") {
			t.Errorf("%s: Print_Area want $A$1:$D$5, got %q", sheet, got)
		}
	}
}

// TestGenerateExcel_RoundTrip: the workbook must survive a save/re-open
// cycle — row/column/merge manipulation can produce archives that excelize
// writes without error but that are structurally broken, and only a re-open
// catches that.
func TestGenerateExcel_RoundTrip(t *testing.T) {
	f := generate(t, fixtureSummary())
	var buf bytes.Buffer
	if _, err := f.WriteTo(&buf); err != nil {
		t.Fatalf("WriteTo: %v", err)
	}
	r, err := excelize.OpenReader(&buf)
	if err != nil {
		t.Fatalf("re-open rendered workbook: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })

	expectString(t, r, "Hajm", "B5", "Чарвак ГЭС")
	expectFloat(t, r, "Quvvat", "E6", 6.667)
	if fx := cellFormula(t, r, "Hajm", "F4"); !strings.Contains(fx, "SUM(C4:E4)") {
		t.Errorf("Hajm!F4 after round-trip: want SUM(C4:E4), got %q", fx)
	}
	if have := mergeSet(t, r, "Oqim"); !have["A1:F1"] || !have["A3:B3"] {
		t.Errorf("Oqim after round-trip: merges lost; have %v", have)
	}
}
