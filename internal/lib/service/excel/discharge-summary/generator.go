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

	"srmt-admin/internal/lib/model/discharge"

	"github.com/xuri/excelize/v2"
)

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
	return nil, fmt.Errorf("dischargesummary: not implemented")
}
