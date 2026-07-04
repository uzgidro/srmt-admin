// Package minimicro renders the daily production summary for small (mini)
// and micro hydro plants (шаблон mini-micro-prod.xlsx). It is the little
// sibling of the ges-prod report (internal/lib/service/excel/ges): same
// per-station metrics, but no previous-year block and grouping by
// organization type into two sections — «Кичик ГЭСлар» (mini) and
// «микроГЭСлар» (micro) — each with its own subtotal.
//
// The template is a seed: header (rows 1-6), a mini section title +
// one station seed row + subtotal (rows 7-9), and a micro section title +
// one station seed row + subtotal (rows 10-12). The generator clones the
// station seed rows bottom-up (micro before mini, so the insert-shift does
// not invalidate the mini row indices), fills 21 columns A..U per station,
// writes section subtotal SUM formulas, and lays the sheet out landscape
// A4 fit-to-width for the PDF.
package minimicro

import (
	"fmt"
	"time"

	gesreport "srmt-admin/internal/lib/model/ges-report"
	"srmt-admin/internal/lib/service/excel/templates"

	"github.com/xuri/excelize/v2"
)

// Station is one report row: the station's assembled daily report data
// plus its year-to-date plan (column D). Slice order is final — the
// handler has already filtered by type and sorted by ges_config.sort_order.
type Station struct {
	Report  gesreport.StationReport
	YTDPlan float64
}

// ExcelParams bundles everything needed to render the workbook.
type ExcelParams struct {
	Mini  []Station // «Кичик ГЭСлар» section, in final order
	Micro []Station // «микроГЭСлар» section, in final order
	Date  time.Time // data date (?date=); U3 header shows Date+1
	Loc   *time.Location
}

// Generator renders the mini/micro production workbook.
type Generator struct {
	overrideDir string
}

// New binds the generator to an optional override directory for the
// embedded template (empty or missing file → embedded copy is used).
func New(overrideDir string) *Generator {
	return &Generator{overrideDir: overrideDir}
}

// Template layout constants — the seed row indices before any expansion.
const (
	templateMiniSeedRow  = 8  // mini station seed row (A8="1")
	templateMicroSeedRow = 11 // micro station seed row (blank, styled)
	lastCol              = "U"
)

// monthNamesRu maps time.Month-1 to the nominative, capitalized Russian
// month name. Used for the D5 «Режа (Январь-<Месяц>)» header. The lowercase
// accessor derives the J5/K5 form.
var monthNamesRu = [12]string{
	"Январь", "Февраль", "Март", "Апрель", "Май", "Июнь",
	"Июль", "Август", "Сентябрь", "Октябрь", "Ноябрь", "Декабрь",
}

// monthNameRuLower returns the lowercase Russian month name (e.g. "июль")
// for the header's K5 cell.
func monthNameRuLower(m time.Month) string {
	return []string{
		"январь", "февраль", "март", "апрель", "май", "июнь",
		"июль", "август", "сентябрь", "октябрь", "ноябрь", "декабрь",
	}[int(m)-1]
}

// section describes one filled section after row expansion: the concrete
// row indices its station rows and subtotal ended up at. When len==0 the
// seed was removed and firstRow/lastRow are meaningless (hasRows == false).
type section struct {
	stations    []Station
	firstRow    int // first station data row (valid only when hasRows)
	lastRow     int // last station data row (valid only when hasRows)
	subtotalRow int // subtotal row (always valid)
}

func (s section) hasRows() bool { return len(s.stations) > 0 }

// GenerateExcel renders the workbook. Caller owns the returned file and
// must Close() it.
func (g *Generator) GenerateExcel(p ExcelParams) (*excelize.File, error) {
	f, err := templates.Open(templates.MiniMicroProd, g.overrideDir)
	if err != nil {
		return nil, fmt.Errorf("open template: %w", err)
	}

	// Phase 1: keep the template's sheet name ("Мини микро") — unlike ges-prod
	// this report is not renamed to the data date.
	sheet := f.GetSheetList()[0]

	var writeErr error
	set := func(cell string, value any) {
		if writeErr != nil {
			return
		}
		if err := f.SetCellValue(sheet, cell, value); err != nil {
			writeErr = fmt.Errorf("set %s: %w", cell, err)
		}
	}
	setFormula := func(cell, formula string) {
		if writeErr != nil {
			return
		}
		if err := f.SetCellFormula(sheet, cell, formula); err != nil {
			writeErr = fmt.Errorf("set formula %s: %w", cell, err)
		}
	}

	// Phase 2: header dates.
	// U3 = data date + 1 in "2.01.2006 й." (Russian, day-then-month, no
	// zero-padding — e.g. "5.07.2026 й.").
	nextDay := p.Date.AddDate(0, 0, 1)
	set("U3", nextDay.Format("2.01.2006")+" й.")
	// J5 = day-of-month of the data date as a bare string.
	set("J5", fmt.Sprintf("%d", p.Date.Day()))
	// K5 = lowercase Russian month name of the data date.
	set("K5", monthNameRuLower(p.Date.Month()))
	// D5 = «Режа  (Январь-<Месяц>)» with the capitalized nominative month.
	set("D5", fmt.Sprintf("Режа  (Январь-%s)", monthNamesRu[int(p.Date.Month())-1]))

	if writeErr != nil {
		_ = f.Close()
		return nil, writeErr
	}

	// Phase 3: expand the station seed rows and compute concrete boundaries.
	// Process micro (bottom) BEFORE mini (top): micro's seed row (11) is
	// always below mini's seed row (8), so cloning/removing micro rows shifts
	// only rows at or below the operation point and never invalidates the
	// fixed mini seed index. DuplicateRowTo inserts a new row at the target
	// (shifting the rest down) and copies the seed's content+style into it;
	// the A9:B9 / A12:B12 subtotal merges ride the shift automatically.
	// RemoveRow on an empty section pulls its subtotal up directly beneath the
	// section title.
	mini, micro, err := expandSections(f, sheet, p.Mini, p.Micro)
	if err != nil {
		_ = f.Close()
		return nil, err
	}

	// Phase 4: fill each section — station rows first (21 columns A..U), then
	// the subtotal row (per-column SUM + per-row plan formulas).
	fillSection(f, sheet, mini, set, setFormula)
	fillSection(f, sheet, micro, set, setFormula)

	if writeErr != nil {
		_ = f.Close()
		return nil, writeErr
	}

	// lastRow of the printed extent is the lower section's subtotal.
	lastRow := micro.subtotalRow
	if mini.subtotalRow > lastRow {
		lastRow = mini.subtotalRow
	}

	// Phase 5: rebind Print_Area to the actual extent. The template does not
	// define one; SetDefinedName refuses duplicates, so delete first (ignore
	// the error — an override template may not carry the name).
	printAreaRef := fmt.Sprintf("'%s'!$A$1:$%s$%d", sheet, lastCol, lastRow)
	_ = f.DeleteDefinedName(&excelize.DefinedName{Name: "_xlnm.Print_Area", Scope: sheet})
	if err := f.SetDefinedName(&excelize.DefinedName{
		Name:     "_xlnm.Print_Area",
		RefersTo: printAreaRef,
		Scope:    sheet,
	}); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("set print_area: %w", err)
	}

	// Phase 6: page setup so all 21 columns fit one page width on print / PDF.
	// Landscape A4, fit-to-page with FitToWidth=1 (all columns on one
	// horizontal page) and FitToHeight=0 (long station lists may span several
	// pages down). FitToWidth/FitToHeight only take effect when the sheet's
	// fitToPage flag is on, so set both. Tight margins leave the width for data.
	if err := f.SetSheetProps(sheet, &excelize.SheetPropsOptions{
		FitToPage: boolPtr(true),
	}); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("set sheet props: %w", err)
	}
	if err := f.SetPageLayout(sheet, &excelize.PageLayoutOptions{
		Orientation: strPtr("landscape"),
		Size:        intPtr(9), // A4
		FitToWidth:  intPtr(1),
		FitToHeight: intPtr(0),
	}); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("set page layout: %w", err)
	}
	margin := 0.3
	header := 0.2
	footer := 0.0
	if err := f.SetPageMargins(sheet, &excelize.PageLayoutMarginsOptions{
		Top: &margin, Bottom: &margin, Left: &margin, Right: &margin,
		Header: &header, Footer: &footer,
	}); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("set page margins: %w", err)
	}

	if err := f.UpdateLinkedValue(); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("recalculate formulas: %w", err)
	}
	return f, nil
}

// expandSections clones (or removes) the two station seed rows and returns
// each section with its concrete post-expansion row indices.
//
// Micro is expanded first (its seed is below mini's), so mini's seed index
// stays fixed. After both expansions the layout is deterministic:
//
//	mini title | nMini station rows | mini subtotal |
//	micro title | nMicro station rows | micro subtotal
//
// An empty section has its seed removed so the subtotal sits directly under
// the section title.
func expandSections(f *excelize.File, sheet string, miniStations, microStations []Station) (mini, micro section, err error) {
	nMini := len(miniStations)
	nMicro := len(microStations)

	// Expand micro (bottom section) first.
	if nMicro == 0 {
		if err := f.RemoveRow(sheet, templateMicroSeedRow); err != nil {
			return mini, micro, fmt.Errorf("remove micro seed row: %w", err)
		}
	} else {
		for k := 1; k < nMicro; k++ {
			if err := f.DuplicateRowTo(sheet, templateMicroSeedRow, templateMicroSeedRow+k); err != nil {
				return mini, micro, fmt.Errorf("duplicate micro row %d: %w", k, err)
			}
		}
	}

	// Expand mini (top section). Its seed row is unchanged by the micro work.
	if nMini == 0 {
		if err := f.RemoveRow(sheet, templateMiniSeedRow); err != nil {
			return mini, micro, fmt.Errorf("remove mini seed row: %w", err)
		}
	} else {
		for k := 1; k < nMini; k++ {
			if err := f.DuplicateRowTo(sheet, templateMiniSeedRow, templateMiniSeedRow+k); err != nil {
				return mini, micro, fmt.Errorf("duplicate mini row %d: %w", k, err)
			}
		}
	}

	// Compute concrete boundaries. Mini section starts at the template mini
	// seed row; its footprint below the title is nMini station rows plus one
	// subtotal (or just the subtotal when empty).
	mini.stations = miniStations
	if nMini > 0 {
		mini.firstRow = templateMiniSeedRow
		mini.lastRow = templateMiniSeedRow + nMini - 1
		mini.subtotalRow = mini.lastRow + 1
	} else {
		// Seed removed → the (former row-9) subtotal shifted up to row 8.
		mini.subtotalRow = templateMiniSeedRow
	}

	// The micro title sits one row below the mini subtotal; the micro station
	// rows and subtotal follow.
	microTitleRow := mini.subtotalRow + 1
	micro.stations = microStations
	if nMicro > 0 {
		micro.firstRow = microTitleRow + 1
		micro.lastRow = micro.firstRow + nMicro - 1
		micro.subtotalRow = micro.lastRow + 1
	} else {
		micro.subtotalRow = microTitleRow + 1
	}

	return mini, micro, nil
}

// fillSection writes the 21-column station rows and the section subtotal.
func fillSection(f *excelize.File, sheet string, sec section,
	set func(cell string, value any), setFormula func(cell, formula string)) {

	for i, st := range sec.stations {
		row := sec.firstRow + i
		fillStationRow(f, sheet, row, i+1, st, set)
	}

	fillSubtotalRow(f, sheet, sec, setFormula)
}

// fillStationRow fills the 21 columns A..U for one station. num is the 1-based
// position within the section (column A). The mapping mirrors ges-prod's
// fillStationRow minus the previous-year block; see the package doc and the
// task spec for the source of each column.
func fillStationRow(f *excelize.File, sheet string, row, num int, st Station, set func(cell string, value any)) {
	s := st.Report
	c := s.Current
	d := s.Diffs
	agg := s.Aggregations
	cfg := s.Config

	// A = 1-based row number within the section (string).
	set(cell("A", row), fmt.Sprintf("%d", num))
	// B = name.
	set(cell("B", row), s.Name)
	// C = installed capacity (always present).
	setCellFloatVal(f, sheet, cell("C", row), cfg.InstalledCapacityMWt)
	// D = station YTD plan (from Station.YTDPlan).
	setCellFloatVal(f, sheet, cell("D", row), st.YTDPlan)
	// E = water head (nil → blank).
	setCellFloat(f, sheet, cell("E", row), c.WaterHeadM)
	// F = reservoir income.
	setCellFloat(f, sheet, cell("F", row), c.ReservoirIncomeM3s)
	// G = income change (delta).
	setCellFloat(f, sheet, cell("G", row), d.IncomeChangeM3s)
	// H = total outflow.
	setCellFloat(f, sheet, cell("H", row), c.TotalOutflowM3s)
	// I = GES flow.
	setCellFloat(f, sheet, cell("I", row), c.GESFlowM3s)
	// J = GES flow change (delta).
	setCellFloat(f, sheet, cell("J", row), d.GESFlowChangeM3s)
	// K = idle discharge — zero → blank (operators read blank as "no discharge").
	setCellFloatNonZero(f, sheet, cell("K", row), c.IdleDischargeM3s)
	// L = total aggregates (int).
	setCellInt(f, sheet, cell("L", row), cfg.TotalAggregates)
	// M = working aggregates (int).
	setCellInt(f, sheet, cell("M", row), c.WorkingAggregates)
	// N = average working power.
	setCellFloatVal(f, sheet, cell("N", row), c.PowerMWt)
	// O = daily power change (delta, nil → blank).
	setCellFloat(f, sheet, cell("O", row), d.PowerChangeMWt)
	// P = daily production.
	setCellFloatVal(f, sheet, cell("P", row), c.DailyProductionMlnKWh)
	// Q = daily production change (delta, nil → blank).
	setCellFloat(f, sheet, cell("Q", row), d.ProductionChange)
	// R = MTD production.
	setCellFloatVal(f, sheet, cell("R", row), agg.MTDProductionMlnKWh)
	// S = YTD production.
	setCellFloatVal(f, sheet, cell("S", row), agg.YTDProductionMlnKWh)
	// T/U = plan percent / difference — written below (not from the template).
	writePlanFormulas(f, sheet, row)
}

// fillSubtotalRow writes the per-column SUM formulas and the plan formulas
// for the section's subtotal row. When the section has no station rows, the
// SUM columns are left blank (nothing to sum) but the plan formulas still
// reference the subtotal's own (empty) S/D cells, matching ges-prod's habit
// of always writing the formula shell.
func fillSubtotalRow(f *excelize.File, sheet string, sec section,
	setFormula func(cell, formula string)) {

	row := sec.subtotalRow

	// Columns that are clearly additive across the section's station rows.
	// This mirrors ges-prod's cascade/grand aggregation: capacities, plan,
	// flows, aggregate counts, powers (including the power-change delta O and
	// production-change delta Q, both summed by ges-prod), and productions.
	// Non-additive columns — E (head, an average), G/J (income / ges-flow
	// change deltas that ges-prod does not aggregate) and K (idle discharge,
	// kept blank so operators read "no discharge") — are left blank.
	sumCols := []string{"C", "D", "F", "H", "I", "L", "M", "N", "O", "P", "Q", "R", "S"}
	if sec.hasRows() {
		for _, col := range sumCols {
			setFormula(cell(col, row), fmt.Sprintf("SUM(%s%d:%s%d)", col, sec.firstRow, col, sec.lastRow))
		}
	}

	// T/U plan formulas on the subtotal's own row.
	writePlanFormulas(f, sheet, row)
}

// writePlanFormulas writes T = IFERROR(S/D,0) (percent to plan) and
// U = S-D (difference) for the given row. DuplicateRowTo copies formula text
// verbatim without rewriting references, so the generator always writes these
// per-row rather than relying on the template.
//
// T is a bare ratio, NOT multiplied by 100: the template's T column carries
// the built-in percent format (numFmtID 9 = "0%"), which does the ×100 at
// display time. A stored 0.56 renders as "56%"; multiplying in the formula
// would render "5600%".
func writePlanFormulas(f *excelize.File, sheet string, row int) {
	_ = f.SetCellFormula(sheet, cell("T", row), fmt.Sprintf("IFERROR(S%[1]d/D%[1]d,0)", row))
	_ = f.SetCellFormula(sheet, cell("U", row), fmt.Sprintf("S%[1]d-D%[1]d", row))
}

// --- cell helpers (re-implemented from ges-prod, unexported there) ---

// setCellFloat writes a nullable float, leaving the cell blank when nil.
func setCellFloat(f *excelize.File, sheet, cell string, v *float64) {
	if v != nil {
		_ = f.SetCellValue(sheet, cell, *v)
	}
}

// setCellFloatVal writes a non-nullable float unconditionally.
func setCellFloatVal(f *excelize.File, sheet, cell string, v float64) {
	_ = f.SetCellValue(sheet, cell, v)
}

// setCellFloatNonZero writes a nullable float, treating both nil and zero as
// "skip": the cell stays blank. Used for idle discharge, where 0 reads as
// noise rather than data.
func setCellFloatNonZero(f *excelize.File, sheet, cell string, v *float64) {
	if v == nil || *v == 0 {
		return
	}
	_ = f.SetCellValue(sheet, cell, *v)
}

// setCellInt writes an integer value.
func setCellInt(f *excelize.File, sheet, cell string, v int) {
	_ = f.SetCellValue(sheet, cell, v)
}

// cell builds an A1-style reference from a column letter and 1-based row.
func cell(col string, row int) string {
	return fmt.Sprintf("%s%d", col, row)
}

// --- page-setup pointer helpers (copied from discharge-summary) ---

func boolPtr(b bool) *bool    { return &b }
func strPtr(s string) *string { return &s }
func intPtr(i int) *int       { return &i }
