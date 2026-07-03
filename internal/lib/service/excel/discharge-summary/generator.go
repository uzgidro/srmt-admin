// Package dischargesummary renders the idle-water-discharge summary
// workbook (шаблон discharge-summary-monthly.xlsx) from a pre-assembled
// discharge.Summary.
//
// The template is a 3-sheet seed (Hajm = volume mln m³, Oqim = avg flow
// m³/s, Quvvat = generation loss in THOUSAND kWh — the summary value in
// kWh is divided by 1000 here, mirroring the SC report). Each sheet is a
// 5-row × 4-column skeleton: title row with a NUMBER placeholder, header
// row, grand-total row, one cascade seed row (C4=SUM(C5:C5)) and one HPP
// seed row. The generator expands it in two dimensions — month columns
// first (while the sheet is still 5 rows tall, so per-cell style copying
// stays cheap), then cascade/HPP rows via DuplicateRowTo, which carries
// the already-widened styling down for free.
package dischargesummary

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"srmt-admin/internal/lib/model/discharge"
	"srmt-admin/internal/lib/service/excel/templates"

	"github.com/xuri/excelize/v2"
)

// Template layout constants (per sheet — all three sheets share the shape).
const (
	headerRow      = 2 // "Т/р" | "ФЛ номи" | month headers | "Хаммаси"
	grandRow       = 3 // "Жами Жамият ГЭСлари бўйича" (A3:B3 merged)
	cascadeSeedRow = 4 // cascade seed: A4="1.", C4=SUM(C5:C5)
	hppSeedRow     = 5 // HPP seed: A5="1.1"
	firstMonthCol  = 3 // column C — first (and, in the seed, only) month
)

// monthNamesRu maps time.Month-1 to the Russian month name used in headers.
var monthNamesRu = [12]string{
	"Январь", "Февраль", "Март", "Апрель", "Май", "Июнь",
	"Июль", "Август", "Сентябрь", "Октябрь", "Ноябрь", "Декабрь",
}

// sheetSpec binds one workbook sheet to its metric.
type sheetSpec struct {
	name string // sheet name in the template
	unit string // header unit suffix: "<Месяц>, <unit>"
	// cell selects the month-cell value from a metric triple. Also used for
	// the Хаммаси column when totalAsValue is set (applied to .Total).
	cell func(m discharge.SummaryMetrics) float64
	// totalAsValue: the Хаммаси column is written as plain values from each
	// level's Total instead of a SUM formula over the month cells. Needed on
	// Oqim: the period average is duration-weighted (Σvolume/Σseconds), and
	// months have different lengths, so summing month averages would be
	// mathematically wrong. Per-month cascade SUMs stay fine — within one
	// bucket every station shares the same duration.
	totalAsValue bool
}

// sheetSpecs — the three sheets, in template order.
var sheetSpecs = []sheetSpec{
	{
		name: "Hajm", unit: "млн.м3",
		cell: func(m discharge.SummaryMetrics) float64 { return m.VolumeMlnM3 },
	},
	{
		name: "Oqim", unit: "м3/с",
		cell:         func(m discharge.SummaryMetrics) float64 { return m.AvgFlowRateM3S },
		totalAsValue: true,
	},
	{
		name: "Quvvat", unit: "тыс.кВт*ч",
		// Summary carries kWh; the sheet shows thousand kWh. The division
		// creates fresh decimals (values arrive rounded to 3), so re-round.
		cell: func(m discharge.SummaryMetrics) float64 { return round3(m.GenerationLossKwh / 1000) },
	},
}

// Generator renders the summary workbook.
type Generator struct {
	overrideDir string
}

// New binds the generator to an optional override directory for the
// embedded template (same contract as the other excel generators: empty
// or missing file → embedded copy is used).
func New(overrideDir string) *Generator {
	return &Generator{overrideDir: overrideDir}
}

// GenerateExcel renders the workbook from an assembled summary. The
// summary must come from buildSummary (handlers/discharge/summary) with
// granularity=month: bucket Period labels are expected in "2006-01" form.
// Caller owns the returned file and must Close() it.
func (g *Generator) GenerateExcel(sum *discharge.Summary) (*excelize.File, error) {
	if sum == nil {
		return nil, fmt.Errorf("nil summary")
	}
	if len(sum.GrandTotal.Buckets) == 0 {
		return nil, fmt.Errorf("summary has no buckets")
	}
	f, err := templates.Open(templates.DischargeSummaryMonthly, g.overrideDir)
	if err != nil {
		return nil, fmt.Errorf("open template: %w", err)
	}

	// Show the year in month headers only when the period spans year
	// boundaries — "Январь" is unambiguous within one year, "Декабрь 2025 /
	// Январь 2026" is not. From/To are "2006-01-02" strings.
	showYear := yearOf(sum.From) != yearOf(sum.To)

	for _, spec := range sheetSpecs {
		if err := fillSheet(f, spec, sum, showYear); err != nil {
			_ = f.Close()
			return nil, fmt.Errorf("sheet %s: %w", spec.name, err)
		}
	}

	if err := f.UpdateLinkedValue(); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("recalculate formulas: %w", err)
	}
	return f, nil
}

// fillSheet expands and fills one sheet: columns first (while the sheet is
// still the 5-row seed), then rows, then values/formulas, then Print_Area.
func fillSheet(f *excelize.File, spec sheetSpec, sum *discharge.Summary, showYear bool) error {
	sheet := spec.name
	months := sum.GrandTotal.Buckets // the shared bucket axis for every level
	m := len(months)

	lastMonthCol := firstMonthCol + m - 1
	totalCol := lastMonthCol + 1
	lastMonthName := colName(lastMonthCol)
	totalName := colName(totalCol)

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

	// Phase 1: title — substitute the NUMBER placeholder with the month
	// count ("... NUMBER ойлик ..." → "... 3 ойлик ...").
	title, err := f.GetCellValue(sheet, "A1")
	if err != nil {
		return fmt.Errorf("read title: %w", err)
	}
	set("A1", strings.ReplaceAll(title, "NUMBER", strconv.Itoa(m)))

	// Phase 2: column expansion, while the sheet is still 5 rows tall.
	// excelize has no column duplication, so: insert M-1 blank columns
	// before the Хаммаси column (which shifts right keeping its own
	// text/style), then copy column C's width and per-row cell styles onto
	// the new month columns.
	if m > 1 {
		if err := f.InsertCols(sheet, "D", m-1); err != nil {
			return fmt.Errorf("insert %d month columns: %w", m-1, err)
		}
		width, err := f.GetColWidth(sheet, "C")
		if err != nil {
			return fmt.Errorf("get column C width: %w", err)
		}
		for col := firstMonthCol + 1; col <= lastMonthCol; col++ {
			name := colName(col)
			if err := f.SetColWidth(sheet, name, name, width); err != nil {
				return fmt.Errorf("set width of column %s: %w", name, err)
			}
			// Rows 1..5: row 1 too — the new cells sit inside the rebuilt
			// title merge, and Excel draws a merged range's borders from
			// the underlying cells, so an unstyled D1/E1 would leave gaps
			// in the title border. C1 is an interior title cell — exactly
			// the style the new interior columns need.
			for row := 1; row <= hppSeedRow; row++ {
				styleID, err := f.GetCellStyle(sheet, fmt.Sprintf("C%d", row))
				if err != nil {
					return fmt.Errorf("get style C%d: %w", row, err)
				}
				cell := fmt.Sprintf("%s%d", name, row)
				if err := f.SetCellStyle(sheet, cell, cell, styleID); err != nil {
					return fmt.Errorf("copy style to %s: %w", cell, err)
				}
			}
		}
	}

	// Rebuild the title merge explicitly: InsertCols may or may not have
	// auto-expanded A1:D1 — don't rely on it. Row 1 holds only the title,
	// so unmerging the whole A1:<totalName>1 rectangle is safe.
	if err := f.UnmergeCell(sheet, "A1", totalName+"1"); err != nil {
		return fmt.Errorf("unmerge title: %w", err)
	}
	if err := f.MergeCell(sheet, "A1", totalName+"1"); err != nil {
		return fmt.Errorf("merge title: %w", err)
	}

	// Month headers — ALL of them, including C2: the period may not start
	// in January, and the template's Quvvat seed header carries a stray
	// trailing comma we deliberately overwrite.
	for i, b := range months {
		header, err := monthHeader(b.Period, showYear, spec.unit)
		if err != nil {
			return err
		}
		set(fmt.Sprintf("%s%d", colName(firstMonthCol+i), headerRow), header)
	}

	// Phase 3: row expansion. Plan, top-down: per cascade — one cascade
	// row, then one row per its HPP. The first cascade reuses seed row 4,
	// its first HPP reuses seed row 5; every subsequent row is APPENDED via
	// DuplicateRowTo (targets strictly increasing from 6, nothing below
	// shifts). DuplicateRowTo copies formulas verbatim — the seed's
	// SUM(C5:C5) lands unchanged in every cloned cascade row — so Phase 4
	// rewrites every cascade formula. buildSummary only emits a cascade
	// when at least one of its stations produced rows, so every cascade is
	// assumed to have ≥1 HPP and row 5 is always consumed by the first
	// cascade's first HPP.
	if len(sum.Cascades) == 0 {
		// Nothing to render below the grand row: drop both seed rows,
		// HPP row first so the cascade row's index doesn't shift under us.
		if err := f.RemoveRow(sheet, hppSeedRow); err != nil {
			return fmt.Errorf("remove HPP seed row: %w", err)
		}
		if err := f.RemoveRow(sheet, cascadeSeedRow); err != nil {
			return fmt.Errorf("remove cascade seed row: %w", err)
		}
	}
	row := cascadeSeedRow
	for _, casc := range sum.Cascades {
		if row > hppSeedRow {
			if err := f.DuplicateRowTo(sheet, cascadeSeedRow, row); err != nil {
				return fmt.Errorf("duplicate cascade row to %d: %w", row, err)
			}
		}
		row++
		for range casc.HPPs {
			if row > hppSeedRow {
				if err := f.DuplicateRowTo(sheet, hppSeedRow, row); err != nil {
					return fmt.Errorf("duplicate HPP row to %d: %w", row, err)
				}
			}
			row++
		}
	}
	lastRow := row - 1 // last data row; grandRow when there are no cascades

	// Phase 4: values and formulas. HPP month cells are plain values;
	// cascade and grand month cells are rewritten SUM/ref formulas; the
	// Хаммаси column is a per-row SUM formula — except on Oqim, where it is
	// a value from the level's Total (see sheetSpec.totalAsValue).
	setTotal := func(rowNum int, total discharge.SummaryMetrics) {
		cell := fmt.Sprintf("%s%d", totalName, rowNum)
		if spec.totalAsValue {
			set(cell, spec.cell(total))
			return
		}
		setFormula(cell, fmt.Sprintf("SUM(C%d:%s%d)", rowNum, lastMonthName, rowNum))
	}

	row = cascadeSeedRow
	cascadeRows := make([]int, 0, len(sum.Cascades))
	for ci, casc := range sum.Cascades {
		cascRow := row
		cascadeRows = append(cascadeRows, cascRow)
		row++

		firstHPPRow := row
		for hi, hpp := range casc.HPPs {
			set(fmt.Sprintf("A%d", row), fmt.Sprintf("%d.%d", ci+1, hi+1))
			set(fmt.Sprintf("B%d", row), hpp.Name)
			for i := 0; i < m; i++ {
				set(fmt.Sprintf("%s%d", colName(firstMonthCol+i), row), spec.cell(metricAt(hpp.Buckets, i)))
			}
			setTotal(row, hpp.Total)
			row++
		}
		lastHPPRow := row - 1

		set(fmt.Sprintf("A%d", cascRow), fmt.Sprintf("%d.", ci+1))
		// Name may be "" for the pseudo-cascade (stations without a
		// parent organization) — written as-is.
		set(fmt.Sprintf("B%d", cascRow), casc.Name)
		for i := 0; i < m; i++ {
			cn := colName(firstMonthCol + i)
			cell := fmt.Sprintf("%s%d", cn, cascRow)
			if len(casc.HPPs) == 0 {
				// Defensive: a cascade without HPPs has no rows to SUM.
				set(cell, 0.0)
				continue
			}
			setFormula(cell, fmt.Sprintf("SUM(%s%d:%s%d)", cn, firstHPPRow, cn, lastHPPRow))
		}
		setTotal(cascRow, casc.Total)
	}

	// Grand row 3: each month cell sums the cascade rows by explicit refs
	// (they are not contiguous — HPP rows sit between them).
	for i := 0; i < m; i++ {
		cn := colName(firstMonthCol + i)
		cell := fmt.Sprintf("%s%d", cn, grandRow)
		if len(cascadeRows) == 0 {
			set(cell, 0.0)
			continue
		}
		refs := make([]string, len(cascadeRows))
		for j, r := range cascadeRows {
			refs[j] = fmt.Sprintf("%s%d", cn, r)
		}
		setFormula(cell, strings.Join(refs, "+"))
	}
	setTotal(grandRow, sum.GrandTotal.Total)

	if writeErr != nil {
		return writeErr
	}

	// Phase 5: rebind Print_Area to the actual extent. The template ships
	// with the static seed $A$1:$D$5; without this the printout would clip
	// added columns/rows. SetDefinedName refuses duplicates, so delete
	// first (ignore the error — the override template may not define one).
	printAreaRef := fmt.Sprintf("'%s'!$A$1:$%s$%d", sheet, totalName, lastRow)
	_ = f.DeleteDefinedName(&excelize.DefinedName{Name: "_xlnm.Print_Area", Scope: sheet})
	if err := f.SetDefinedName(&excelize.DefinedName{
		Name:     "_xlnm.Print_Area",
		RefersTo: printAreaRef,
		Scope:    sheet,
	}); err != nil {
		return fmt.Errorf("set print_area: %w", err)
	}

	// Phase 6: page setup so every month column + Хаммаси fits on one page
	// width when printed / converted to PDF. Landscape A4, "fit to page" with
	// FitToWidth=1 (all columns on one horizontal page) and FitToHeight=0
	// (do not squeeze the vertical — a long HPP list may span several pages
	// down). FitToWidth/FitToHeight only take effect when the sheet's
	// fitToPage flag is on, so set both. Margins are tight to leave the width
	// for data; these apply to the xlsx printout AND the LibreOffice PDF.
	if err := f.SetSheetProps(sheet, &excelize.SheetPropsOptions{
		FitToPage: boolPtr(true),
	}); err != nil {
		return fmt.Errorf("set sheet props: %w", err)
	}
	if err := f.SetPageLayout(sheet, &excelize.PageLayoutOptions{
		Orientation: strPtr("landscape"),
		Size:        intPtr(9), // A4
		FitToWidth:  intPtr(1),
		FitToHeight: intPtr(0),
	}); err != nil {
		return fmt.Errorf("set page layout: %w", err)
	}
	margin := 0.3
	header := 0.2
	footer := 0.0
	if err := f.SetPageMargins(sheet, &excelize.PageLayoutMarginsOptions{
		Top: &margin, Bottom: &margin, Left: &margin, Right: &margin,
		Header: &header, Footer: &footer,
	}); err != nil {
		return fmt.Errorf("set page margins: %w", err)
	}
	return nil
}

func boolPtr(b bool) *bool { return &b }
func strPtr(s string) *string { return &s }
func intPtr(i int) *int    { return &i }

// monthHeader renders one month-column header, e.g. "Январь, млн.м3" or —
// when the period spans years — "Январь 2026, млн.м3". period is the
// bucket label in "2006-01" form.
func monthHeader(period string, showYear bool, unit string) (string, error) {
	t, err := time.Parse("2006-01", period)
	if err != nil {
		return "", fmt.Errorf("parse bucket period %q (want YYYY-MM): %w", period, err)
	}
	name := monthNamesRu[int(t.Month())-1]
	if showYear {
		name = fmt.Sprintf("%s %d", name, t.Year())
	}
	return name + ", " + unit, nil
}

// metricAt returns buckets[i]'s metrics, or a zero triple past the end.
// buildSummary emits a dense grid (every level carries the full axis), so
// the fallback is purely defensive against hand-crafted input.
func metricAt(buckets []discharge.SummaryBucket, i int) discharge.SummaryMetrics {
	if i >= len(buckets) {
		return discharge.SummaryMetrics{}
	}
	return buckets[i].SummaryMetrics
}

// round3 rounds to 3 decimals — the precision the summary values arrive in.
func round3(v float64) float64 {
	return math.Round(v*1000) / 1000
}

// yearOf extracts the year from a "2006-01-02" date string.
func yearOf(date string) string {
	if len(date) >= 4 {
		return date[:4]
	}
	return date
}

// colName converts a 1-based column number to its Excel name. The only
// error ColumnNumberToName can return is for out-of-range input, which the
// callers' arithmetic (3 + bucket index) cannot produce.
func colName(n int) string {
	s, _ := excelize.ColumnNumberToName(n)
	return s
}
