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

// GenerateExcel renders the workbook. Caller owns the returned file and
// must Close() it.
func (g *Generator) GenerateExcel(p ExcelParams) (*excelize.File, error) {
	return nil, fmt.Errorf("minimicro: not implemented")
}
