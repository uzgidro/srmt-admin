package minimicro

import (
	"strings"
	"testing"
	"time"

	gesreport "srmt-admin/internal/lib/model/ges-report"

	"github.com/xuri/excelize/v2"
)

// tashkent is a fixed +05:00 zone so the tests do not depend on the host's
// tzdata (Asia/Tashkent has been a constant +05:00 with no DST for decades).
var tashkent = time.FixedZone("Asia/Tashkent", 5*60*60)

// fptr returns a pointer to v — the report model carries *float64 for every
// nullable water/diff field.
func fptr(v float64) *float64 { return &v }

// station builds a StationReport with distinct, hand-computable values. The
// caller passes the fields the tests actually assert on; everything else stays
// zero/nil. head is passed as a pointer so a test can exercise the nil→blank
// path by passing nil.
func station(name string, capacity, income, outflow, gesFlow, idle, power, dailyProd, mtd, ytd float64,
	totalAggr, workingAggr int, head *float64) gesreport.StationReport {
	return gesreport.StationReport{
		Name: name,
		Config: gesreport.StationConfig{
			InstalledCapacityMWt: capacity,
			TotalAggregates:      totalAggr,
		},
		Current: gesreport.CurrentData{
			WaterHeadM:            head,
			ReservoirIncomeM3s:    fptr(income),
			TotalOutflowM3s:       fptr(outflow),
			GESFlowM3s:            fptr(gesFlow),
			IdleDischargeM3s:      fptr(idle),
			WorkingAggregates:     workingAggr,
			PowerMWt:              power,
			DailyProductionMlnKWh: dailyProd,
		},
		Diffs: gesreport.DiffData{
			IncomeChangeM3s:  fptr(1.0),
			GESFlowChangeM3s: fptr(2.0),
			PowerChangeMWt:   fptr(3.0),
			ProductionChange: fptr(4.0),
		},
		Aggregations: gesreport.Aggregations{
			MTDProductionMlnKWh: mtd,
			YTDProductionMlnKWh: ytd,
		},
	}
}

// fixtureParams builds the 2-mini / 3-micro workbook input.
//
// Verified final layout after cloning (see generator.go, expandSections):
//
//	row  7: mini title  «Кичик ГЭСлар»
//	row  8: mini station 1  (A="1")
//	row  9: mini station 2  (A="2")
//	row 10: mini subtotal  «Кичик ГЭСлар бўйича жами:»
//	row 11: micro title  «микроГЭСлар»
//	row 12: micro station 1  (A="1")
//	row 13: micro station 2  (A="2")
//	row 14: micro station 3  (A="3")
//	row 15: micro subtotal  «микроГЭСлар бўйича жами:»  (= lastRow)
func fixtureParams() ExcelParams {
	return ExcelParams{
		Mini: []Station{
			// mini-1 has a non-zero idle discharge and a non-nil head.
			{Report: station("Мини-1", 1.5, 10, 20, 15, 0.7, 2.5, 0.11, 3.3, 40.5, 3, 2, fptr(12.5)), YTDPlan: 50.0},
			// mini-2 has a ZERO idle discharge (→ blank) and a NIL head (→ blank).
			{Report: station("Мини-2", 2.5, 11, 21, 16, 0, 3.5, 0.22, 4.4, 55.5, 4, 3, nil), YTDPlan: 60.0},
		},
		Micro: []Station{
			{Report: station("Микро-1", 0.5, 5, 8, 6, 0.1, 0.9, 0.01, 1.1, 10.5, 2, 1, fptr(5.0)), YTDPlan: 12.0},
			{Report: station("Микро-2", 0.6, 6, 9, 7, 0.2, 1.0, 0.02, 1.2, 11.5, 2, 2, fptr(6.0)), YTDPlan: 13.0},
			{Report: station("Микро-3", 0.7, 7, 10, 8, 0.3, 1.1, 0.03, 1.3, 12.5, 3, 2, fptr(7.0)), YTDPlan: 14.0},
		},
		Date: time.Date(2026, 7, 4, 0, 0, 0, 0, tashkent),
		Loc:  tashkent,
	}
}

// render runs the generator and fails the test on error. Caller must Close.
func render(t *testing.T, p ExcelParams) *excelize.File {
	t.Helper()
	f, err := New("").GenerateExcel(p)
	if err != nil {
		t.Fatalf("GenerateExcel: %v", err)
	}
	return f
}

func sheetName(t *testing.T, f *excelize.File) string {
	t.Helper()
	list := f.GetSheetList()
	if len(list) == 0 {
		t.Fatal("no sheets in workbook")
	}
	return list[0]
}

func rawCell(t *testing.T, f *excelize.File, sheet, cell string) string {
	t.Helper()
	v, err := f.GetCellValue(sheet, cell, excelize.Options{RawCellValue: true})
	if err != nil {
		t.Fatalf("GetCellValue %s: %v", cell, err)
	}
	return v
}

// TestSheetNamePreserved: unlike ges-prod the sheet is NOT renamed to the date.
func TestSheetNamePreserved(t *testing.T) {
	f := render(t, fixtureParams())
	defer f.Close()
	if got := sheetName(t, f); got != "Мини микро" {
		t.Errorf("sheet name = %q, want %q", got, "Мини микро")
	}
}

// TestHeaderDates: U3 = date+1 in "2.01.2006 й." Russian form; J5 = day; K5 =
// lowercase month; D5 = "Режа  (Январь-<Месяц>)".
func TestHeaderDates(t *testing.T) {
	f := render(t, fixtureParams())
	defer f.Close()
	sheet := sheetName(t, f)

	if u3 := rawCell(t, f, sheet, "U3"); !strings.Contains(u3, "5.07.2026") {
		t.Errorf("U3 = %q, want to contain %q", u3, "5.07.2026")
	}
	if j5 := rawCell(t, f, sheet, "J5"); j5 != "4" {
		t.Errorf("J5 = %q, want %q", j5, "4")
	}
	if k5 := rawCell(t, f, sheet, "K5"); k5 != "июль" {
		t.Errorf("K5 = %q, want %q", k5, "июль")
	}
	if d5 := rawCell(t, f, sheet, "D5"); !strings.Contains(d5, "Январь-Июль") {
		t.Errorf("D5 = %q, want to contain %q", d5, "Январь-Июль")
	}
}

// TestLayoutAndNumbering: the exact final row positions and per-section A
// numbering / B names after cloning.
func TestLayoutAndNumbering(t *testing.T) {
	f := render(t, fixtureParams())
	defer f.Close()
	sheet := sheetName(t, f)

	// Section titles (merged, so read the top-left).
	if v := rawCell(t, f, sheet, "A7"); v != "Кичик ГЭСлар" {
		t.Errorf("A7 (mini title) = %q", v)
	}
	if v := rawCell(t, f, sheet, "A10"); v != "Кичик ГЭСлар бўйича жами:" {
		t.Errorf("A10 (mini subtotal) = %q", v)
	}
	if v := rawCell(t, f, sheet, "A11"); v != "микроГЭСлар" {
		t.Errorf("A11 (micro title) = %q", v)
	}
	if v := rawCell(t, f, sheet, "A15"); v != "микроГЭСлар бўйича жами:" {
		t.Errorf("A15 (micro subtotal) = %q", v)
	}

	// Mini station rows 8-9: A numbering resets to 1, then 2. B = name.
	if v := rawCell(t, f, sheet, "A8"); v != "1" {
		t.Errorf("A8 = %q, want 1", v)
	}
	if v := rawCell(t, f, sheet, "A9"); v != "2" {
		t.Errorf("A9 = %q, want 2", v)
	}
	if v := rawCell(t, f, sheet, "B8"); v != "Мини-1" {
		t.Errorf("B8 = %q, want Мини-1", v)
	}
	if v := rawCell(t, f, sheet, "B9"); v != "Мини-2" {
		t.Errorf("B9 = %q, want Мини-2", v)
	}

	// Micro station rows 12-14: A numbering resets to 1,2,3.
	if v := rawCell(t, f, sheet, "A12"); v != "1" {
		t.Errorf("A12 = %q, want 1", v)
	}
	if v := rawCell(t, f, sheet, "A13"); v != "2" {
		t.Errorf("A13 = %q, want 2", v)
	}
	if v := rawCell(t, f, sheet, "A14"); v != "3" {
		t.Errorf("A14 = %q, want 3", v)
	}
	if v := rawCell(t, f, sheet, "B12"); v != "Микро-1" {
		t.Errorf("B12 = %q, want Микро-1", v)
	}
	if v := rawCell(t, f, sheet, "B14"); v != "Микро-3" {
		t.Errorf("B14 = %q, want Микро-3", v)
	}
}

// TestStationValues spot-checks cells across the column mapping.
func TestStationValues(t *testing.T) {
	f := render(t, fixtureParams())
	defer f.Close()
	sheet := sheetName(t, f)

	// C8 = mini-1 capacity 1.5.
	if v := rawCell(t, f, sheet, "C8"); v != "1.5" {
		t.Errorf("C8 (capacity) = %q, want 1.5", v)
	}
	// D8 = mini-1 YTD plan 50 (from Station.YTDPlan).
	if v := rawCell(t, f, sheet, "D8"); v != "50" {
		t.Errorf("D8 (plan) = %q, want 50", v)
	}
	// P8 = mini-1 daily production 0.11.
	if v := rawCell(t, f, sheet, "P8"); v != "0.11" {
		t.Errorf("P8 (daily production) = %q, want 0.11", v)
	}
	// F8 = mini-1 reservoir income 10.
	if v := rawCell(t, f, sheet, "F8"); v != "10" {
		t.Errorf("F8 (income) = %q, want 10", v)
	}
	// L8 = mini-1 total aggregates 3 (int).
	if v := rawCell(t, f, sheet, "L8"); v != "3" {
		t.Errorf("L8 (total aggregates) = %q, want 3", v)
	}
	// M8 = mini-1 working aggregates 2 (int).
	if v := rawCell(t, f, sheet, "M8"); v != "2" {
		t.Errorf("M8 (working aggregates) = %q, want 2", v)
	}
	// S8 = mini-1 YTD production 40.5.
	if v := rawCell(t, f, sheet, "S8"); v != "40.5" {
		t.Errorf("S8 (YTD production) = %q, want 40.5", v)
	}
}

// TestIdleDischargeNonZeroBlank: K is setCellFloatNonZero — a non-zero idle
// writes the value, a zero idle leaves the cell blank.
func TestIdleDischargeNonZeroBlank(t *testing.T) {
	f := render(t, fixtureParams())
	defer f.Close()
	sheet := sheetName(t, f)

	// mini-1 idle 0.7 → K8 = "0.7".
	if v := rawCell(t, f, sheet, "K8"); v != "0.7" {
		t.Errorf("K8 (idle nonzero) = %q, want 0.7", v)
	}
	// mini-2 idle 0.0 → K9 blank.
	if v := rawCell(t, f, sheet, "K9"); v != "" {
		t.Errorf("K9 (idle zero) = %q, want blank", v)
	}
}

// TestNilHeadBlank: WaterHeadM nil (mini-2) → E9 blank; non-nil (mini-1) → value.
func TestNilHeadBlank(t *testing.T) {
	f := render(t, fixtureParams())
	defer f.Close()
	sheet := sheetName(t, f)

	if v := rawCell(t, f, sheet, "E8"); v != "12.5" {
		t.Errorf("E8 (head present) = %q, want 12.5", v)
	}
	if v := rawCell(t, f, sheet, "E9"); v != "" {
		t.Errorf("E9 (head nil) = %q, want blank", v)
	}
}

// TestSubtotalSumFormulas: the subtotal SUM formulas reference the correct
// per-section station range.
func TestSubtotalSumFormulas(t *testing.T) {
	f := render(t, fixtureParams())
	defer f.Close()
	sheet := sheetName(t, f)

	// Mini subtotal row 10 sums the mini station rows 8:9.
	miniC, err := f.GetCellFormula(sheet, "C10")
	if err != nil {
		t.Fatalf("GetCellFormula C10: %v", err)
	}
	if !strings.Contains(miniC, "SUM(C8:C9)") {
		t.Errorf("C10 mini subtotal formula = %q, want SUM(C8:C9)", miniC)
	}
	// D column (plan) also sums.
	miniD, _ := f.GetCellFormula(sheet, "D10")
	if !strings.Contains(miniD, "SUM(D8:D9)") {
		t.Errorf("D10 mini subtotal formula = %q, want SUM(D8:D9)", miniD)
	}

	// Micro subtotal row 15 sums the micro station rows 12:14.
	microC, _ := f.GetCellFormula(sheet, "C15")
	if !strings.Contains(microC, "SUM(C12:C14)") {
		t.Errorf("C15 micro subtotal formula = %q, want SUM(C12:C14)", microC)
	}
	microS, _ := f.GetCellFormula(sheet, "S15")
	if !strings.Contains(microS, "SUM(S12:S14)") {
		t.Errorf("S15 micro subtotal formula = %q, want SUM(S12:S14)", microS)
	}
}

// TestPerRowPlanFormulas: T/U per-station formulas are written by the
// generator (not relied upon from the template).
//
// The template's T column carries the built-in percent number format
// (numFmtID 9 = "0%"), which multiplies the stored value by 100 at display
// time. The formula therefore must NOT multiply by 100 itself — a stored
// 0.56 renders as "56%"; a stored 56 would render as "5600%". Regression
// pin for the double-multiplication bug caught against the hand-made
// report.
func TestPerRowPlanFormulas(t *testing.T) {
	f := render(t, fixtureParams())
	defer f.Close()
	sheet := sheetName(t, f)

	// T8 = IFERROR(S8/D8,0) — ratio only; the 0% format does the ×100.
	t8, _ := f.GetCellFormula(sheet, "T8")
	if t8 != "IFERROR(S8/D8,0)" {
		t.Errorf("T8 formula = %q, want IFERROR(S8/D8,0) (no *100 — cell format is 0%%)", t8)
	}
	// U8 = S8-D8.
	u8, _ := f.GetCellFormula(sheet, "U8")
	if !strings.Contains(u8, "S8-D8") {
		t.Errorf("U8 formula = %q, want S8-D8", u8)
	}

	// Subtotal rows carry the same formula form on their own row.
	t10, _ := f.GetCellFormula(sheet, "T10")
	if t10 != "IFERROR(S10/D10,0)" {
		t.Errorf("T10 subtotal formula = %q, want IFERROR(S10/D10,0)", t10)
	}
	u15, _ := f.GetCellFormula(sheet, "U15")
	if !strings.Contains(u15, "S15-D15") {
		t.Errorf("U15 subtotal formula = %q, want S15-D15", u15)
	}
}

// TestPageSetup: landscape A4 fit-to-width, FitToPage sheet prop, and
// Print_Area bound to the actual extent.
func TestPageSetup(t *testing.T) {
	f := render(t, fixtureParams())
	defer f.Close()
	sheet := sheetName(t, f)

	layout, err := f.GetPageLayout(sheet)
	if err != nil {
		t.Fatalf("GetPageLayout: %v", err)
	}
	if layout.Orientation == nil || *layout.Orientation != "landscape" {
		t.Errorf("orientation = %v, want landscape", layout.Orientation)
	}
	if layout.FitToWidth == nil || *layout.FitToWidth != 1 {
		t.Errorf("FitToWidth = %v, want 1", layout.FitToWidth)
	}
	if layout.FitToHeight == nil || *layout.FitToHeight != 0 {
		t.Errorf("FitToHeight = %v, want 0", layout.FitToHeight)
	}

	props, err := f.GetSheetProps(sheet)
	if err != nil {
		t.Fatalf("GetSheetProps: %v", err)
	}
	if props.FitToPage == nil || !*props.FitToPage {
		t.Errorf("FitToPage = %v, want true", props.FitToPage)
	}

	// Print_Area = $A$1:$U$15 (lastRow = micro subtotal).
	dns := f.GetDefinedName()
	var printArea string
	for _, dn := range dns {
		if dn.Name == "_xlnm.Print_Area" {
			printArea = dn.RefersTo
		}
	}
	if !strings.Contains(printArea, "$A$1:$U$15") {
		t.Errorf("Print_Area = %q, want to contain $A$1:$U$15", printArea)
	}
}

// TestEmptyMicroSection: Micro=nil → micro seed row removed, micro subtotal
// sits directly under the micro title, no panic.
func TestEmptyMicroSection(t *testing.T) {
	p := fixtureParams()
	p.Micro = nil
	f := render(t, p)
	defer f.Close()
	sheet := sheetName(t, f)

	// Mini unchanged: title 7, stations 8-9, subtotal 10.
	if v := rawCell(t, f, sheet, "A10"); v != "Кичик ГЭСлар бўйича жами:" {
		t.Errorf("A10 (mini subtotal) = %q", v)
	}
	// Micro title now at 11, micro subtotal directly beneath at 12.
	if v := rawCell(t, f, sheet, "A11"); v != "микроГЭСлар" {
		t.Errorf("A11 (micro title) = %q", v)
	}
	if v := rawCell(t, f, sheet, "A12"); v != "микроГЭСлар бўйича жами:" {
		t.Errorf("A12 (micro subtotal) = %q, want directly under micro title", v)
	}

	// Print_Area last row = 12.
	var printArea string
	for _, dn := range f.GetDefinedName() {
		if dn.Name == "_xlnm.Print_Area" {
			printArea = dn.RefersTo
		}
	}
	if !strings.Contains(printArea, "$A$1:$U$12") {
		t.Errorf("Print_Area = %q, want to contain $A$1:$U$12", printArea)
	}
}

// TestEmptyMiniSection: Mini=nil with a populated micro section (mirror of
// TestEmptyMicroSection). The mini seed row is removed so the mini subtotal
// sits directly under the mini title, and every micro boundary below it lands
// correctly.
func TestEmptyMiniSection(t *testing.T) {
	p := fixtureParams()
	p.Mini = nil
	// Keep only two micro stations so the expected layout is compact.
	p.Micro = []Station{
		{Report: station("Микро-1", 0.5, 5, 8, 6, 0.1, 0.9, 0.01, 1.1, 10.5, 2, 1, fptr(5.0)), YTDPlan: 12.0},
		{Report: station("Микро-2", 0.6, 6, 9, 7, 0.2, 1.0, 0.02, 1.2, 11.5, 2, 2, fptr(6.0)), YTDPlan: 13.0},
	}
	f := render(t, p)
	defer f.Close()
	sheet := sheetName(t, f)

	// Mini title 7, mini subtotal directly beneath at 8 (seed removed).
	if v := rawCell(t, f, sheet, "A7"); v != "Кичик ГЭСлар" {
		t.Errorf("A7 (mini title) = %q", v)
	}
	if v := rawCell(t, f, sheet, "A8"); v != "Кичик ГЭСлар бўйича жами:" {
		t.Errorf("A8 = %q, want mini subtotal directly under title", v)
	}

	// Micro title 9, station rows 10-11, subtotal 12.
	if v := rawCell(t, f, sheet, "A9"); v != "микроГЭСлар" {
		t.Errorf("A9 (micro title) = %q", v)
	}
	if v := rawCell(t, f, sheet, "A12"); v != "микроГЭСлар бўйича жами:" {
		t.Errorf("A12 (micro subtotal) = %q", v)
	}

	// Micro A-numbering resets to 1,2; names land in B.
	if v := rawCell(t, f, sheet, "A10"); v != "1" {
		t.Errorf("A10 = %q, want 1", v)
	}
	if v := rawCell(t, f, sheet, "A11"); v != "2" {
		t.Errorf("A11 = %q, want 2", v)
	}
	if v := rawCell(t, f, sheet, "B10"); v != "Микро-1" {
		t.Errorf("B10 = %q, want Микро-1", v)
	}
	if v := rawCell(t, f, sheet, "B11"); v != "Микро-2" {
		t.Errorf("B11 = %q, want Микро-2", v)
	}

	// Print_Area last row = 12.
	var printArea string
	for _, dn := range f.GetDefinedName() {
		if dn.Name == "_xlnm.Print_Area" {
			printArea = dn.RefersTo
		}
	}
	if !strings.Contains(printArea, "$A$1:$U$12") {
		t.Errorf("Print_Area = %q, want to contain $A$1:$U$12", printArea)
	}
}

// TestBothSectionsEmpty: both nil → no panic, header intact, both subtotals
// sit directly under their titles.
func TestBothSectionsEmpty(t *testing.T) {
	p := fixtureParams()
	p.Mini = nil
	p.Micro = nil
	f := render(t, p)
	defer f.Close()
	sheet := sheetName(t, f)

	// Header row 6 label still present (proves the header survived).
	if v := rawCell(t, f, sheet, "B6"); v == "" {
		t.Errorf("B6 header cleared unexpectedly")
	}

	// mini title 7, mini subtotal 8, micro title 9, micro subtotal 10.
	if v := rawCell(t, f, sheet, "A7"); v != "Кичик ГЭСлар" {
		t.Errorf("A7 = %q, want mini title", v)
	}
	if v := rawCell(t, f, sheet, "A8"); v != "Кичик ГЭСлар бўйича жами:" {
		t.Errorf("A8 = %q, want mini subtotal directly under title", v)
	}
	if v := rawCell(t, f, sheet, "A9"); v != "микроГЭСлар" {
		t.Errorf("A9 = %q, want micro title", v)
	}
	if v := rawCell(t, f, sheet, "A10"); v != "микроГЭСлар бўйича жами:" {
		t.Errorf("A10 = %q, want micro subtotal directly under title", v)
	}
}
