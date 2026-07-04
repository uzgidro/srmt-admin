package gesreport

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"time"

	resp "srmt-admin/internal/lib/api/response"
	"srmt-admin/internal/lib/logger/sl"
	model "srmt-admin/internal/lib/model/ges-report"
	minimicro "srmt-admin/internal/lib/service/excel/mini-micro"
	gesreportservice "srmt-admin/internal/lib/service/ges-report"
	"srmt-admin/internal/storage"

	"github.com/go-chi/chi/v5/middleware"
	"github.com/go-chi/render"
	"github.com/xuri/excelize/v2"
)

// MiniMicroExcelGenerator is a local interface over the mini/micro workbook
// generator so the real *minimicro.Generator is swappable for a mock in
// tests. Do not depend on the concrete type here.
type MiniMicroExcelGenerator interface {
	GenerateExcel(p minimicro.ExcelParams) (*excelize.File, error)
}

// ExportGESConfigGetter fetches all GES configs, the source of truth for
// per-station sort order. deps.PgRepo satisfies this via GetAllGESConfigs.
type ExportGESConfigGetter interface {
	GetAllGESConfigs(ctx context.Context) ([]model.Config, error)
}

// sortSentinel places stations that have no ges_config row after all sorted
// ones. It must be larger than any realistic sort_order.
const sortSentinel = 1 << 30

// ExportMiniMicro returns an HTTP handler that generates and downloads the
// daily production summary for mini and micro hydro plants in Excel or PDF.
//
// It reuses BuildDailyReport, flattens every cascade's stations into a single
// slice, keeps only those typed "mini" or "micro" (micro wins when both are
// present; "ges" and untyped stations are dropped), sorts each bucket by
// ges_config.sort_order then Name, wires each station's year-to-date plan, and
// renders through the minimicro generator.
func ExportMiniMicro(
	log *slog.Logger,
	reportSvc ReportBuilder,
	planGetter ExportPlanGetter,
	orgTypesGetter ExportOrgTypesGetter,
	configGetter ExportGESConfigGetter,
	gen MiniMicroExcelGenerator,
	loc *time.Location,
) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		const op = "handlers.ges-report.ExportMiniMicro"
		log := log.With(
			slog.String("op", op),
			slog.String("request_id", middleware.GetReqID(r.Context())),
		)

		// --- parse query params (identical messages to Export) ---

		dateStr := r.URL.Query().Get("date")
		if dateStr == "" {
			render.Status(r, http.StatusBadRequest)
			render.JSON(w, r, resp.BadRequest("date is required (YYYY-MM-DD)"))
			return
		}
		parsedDate, err := time.Parse("2006-01-02", dateStr)
		if err != nil {
			render.Status(r, http.StatusBadRequest)
			render.JSON(w, r, resp.BadRequest("invalid date format, expected YYYY-MM-DD"))
			return
		}

		format := r.URL.Query().Get("format")
		if format == "" {
			format = "excel"
		}
		if format != "excel" && format != "pdf" {
			render.Status(r, http.StatusBadRequest)
			render.JSON(w, r, resp.BadRequest("invalid format, expected 'excel' or 'pdf'"))
			return
		}

		// --- build report (mirrors export.go error handling) ---

		report, err := reportSvc.BuildDailyReport(r.Context(), dateStr, nil)
		if err != nil {
			if errors.Is(err, storage.ErrNotFound) {
				render.Status(r, http.StatusNotFound)
				render.JSON(w, r, resp.NotFound("report data not found"))
				return
			}
			var rve *gesreportservice.ReportValidationError
			if errors.As(err, &rve) {
				log.Warn("report validation rejected export",
					slog.String("code", rve.Code),
					slog.Int("violations", len(rve.Violations)))
				render.Status(r, http.StatusBadRequest)
				render.JSON(w, r, resp.BadRequestStructured(
					rve.Code,
					rve.Error(),
					consumptionViolationsToDetails(rve.Violations),
				))
				return
			}
			log.Error("failed to build daily report", sl.Err(err))
			render.Status(r, http.StatusInternalServerError)
			render.JSON(w, r, resp.InternalServerError("failed to build report"))
			return
		}

		// --- fetch plans, accumulate YTD (months <= current) ---

		year := parsedDate.Year()
		currentMonth := int(parsedDate.Month())
		allMonths := []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12}

		planRows, err := planGetter.GetGESPlansForReport(r.Context(), year, allMonths)
		if err != nil {
			log.Error("failed to fetch plans", sl.Err(err))
			render.Status(r, http.StatusInternalServerError)
			render.JSON(w, r, resp.InternalServerError("failed to fetch production plans"))
			return
		}

		ytdPlans := make(map[int64]float64)
		for _, row := range planRows {
			if row.Month <= currentMonth {
				ytdPlans[row.OrganizationID] += row.PlanMlnKWh
			}
		}

		// --- fetch org types ---

		typesMap, err := orgTypesGetter.GetOrganizationTypesMap(r.Context())
		if err != nil {
			log.Error("failed to fetch organization types", sl.Err(err))
			render.Status(r, http.StatusInternalServerError)
			render.JSON(w, r, resp.InternalServerError("failed to fetch organization types"))
			return
		}

		// --- fetch configs for sort order ---

		configs, err := configGetter.GetAllGESConfigs(r.Context())
		if err != nil {
			log.Error("failed to fetch ges configs", sl.Err(err))
			render.Status(r, http.StatusInternalServerError)
			render.JSON(w, r, resp.InternalServerError("failed to fetch station configuration"))
			return
		}
		sortByOrg := make(map[int64]int, len(configs))
		for _, c := range configs {
			sortByOrg[c.OrganizationID] = c.SortOrder
		}

		// --- flatten + classify stations (micro > mini; ges/untyped skipped) ---

		var mini, micro []minimicro.Station
		for _, cascade := range report.Cascades {
			for _, station := range cascade.Stations {
				types := typesMap[station.OrganizationID]
				bucket := classifyStation(types)
				if bucket == "" {
					continue
				}
				s := minimicro.Station{
					Report:  station,
					YTDPlan: ytdPlans[station.OrganizationID],
				}
				if bucket == "micro" {
					micro = append(micro, s)
				} else {
					mini = append(mini, s)
				}
			}
		}

		sortStations(mini, sortByOrg)
		sortStations(micro, sortByOrg)

		// --- generate Excel ---

		excelFile, err := gen.GenerateExcel(minimicro.ExcelParams{
			Mini:  mini,
			Micro: micro,
			Date:  parsedDate,
			Loc:   loc,
		})
		if err != nil {
			log.Error("failed to generate Excel file", sl.Err(err))
			render.Status(r, http.StatusInternalServerError)
			render.JSON(w, r, resp.InternalServerError("failed to generate Excel file"))
			return
		}
		defer excelFile.Close()

		// --- respond ---

		if format == "excel" {
			exportMiniMicroExcel(w, excelFile, parsedDate, log)
		} else {
			if err := exportPDFMiniMicro(w, excelFile, parsedDate, log); err != nil {
				log.Error("failed to export PDF", sl.Err(err))
				render.Status(r, http.StatusInternalServerError)
				render.JSON(w, r, resp.InternalServerError("failed to convert to PDF"))
			}
		}
	}
}

// classifyStation returns "micro", "mini", or "" (skip) for a station's set of
// org types. Priority is micro > mini; "ges" and any station without a
// mini/micro type are skipped.
func classifyStation(types []string) string {
	hasMini := false
	for _, t := range types {
		if t == "micro" {
			return "micro"
		}
		if t == "mini" {
			hasMini = true
		}
	}
	if hasMini {
		return "mini"
	}
	return ""
}

// sortStations orders a bucket by ges_config.sort_order ascending, then by
// station Name. Stations missing from the sort map sort last (sortSentinel).
func sortStations(stations []minimicro.Station, sortByOrg map[int64]int) {
	sort.SliceStable(stations, func(i, j int) bool {
		si, oki := sortByOrg[stations[i].Report.OrganizationID]
		sj, okj := sortByOrg[stations[j].Report.OrganizationID]
		if !oki {
			si = sortSentinel
		}
		if !okj {
			sj = sortSentinel
		}
		if si != sj {
			return si < sj
		}
		return stations[i].Report.Name < stations[j].Report.Name
	})
}

// exportMiniMicroExcel writes the Excel file to the HTTP response.
func exportMiniMicroExcel(w http.ResponseWriter, f *excelize.File, date time.Time, log *slog.Logger) {
	var buf bytes.Buffer
	if err := f.Write(&buf); err != nil {
		log.Error("failed to write Excel to buffer", sl.Err(err))
		http.Error(w, "failed to prepare Excel file", http.StatusInternalServerError)
		return
	}

	filename := fmt.Sprintf("GES-mini-micro-%s.xlsx", date.Format("2006-01-02"))
	w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=\"%s\"", filename))
	w.Header().Set("Content-Length", fmt.Sprintf("%d", buf.Len()))

	if _, err := w.Write(buf.Bytes()); err != nil {
		log.Error("failed to write response", sl.Err(err))
	}

	log.Info("generated GES mini/micro Excel export",
		slog.String("date", date.Format("2006-01-02")),
		slog.String("filename", filename),
		slog.Int("file_size", buf.Len()),
	)
}

// exportPDFMiniMicro converts the Excel file to PDF using LibreOffice and sends
// it. Unlike exportPDFGes, it does not touch page margins or print titles: the
// minimicro generator already lays the sheet out landscape A4 fit-to-width with
// its own Print_Area, so we only save, convert, and stream.
func exportPDFMiniMicro(w http.ResponseWriter, f *excelize.File, date time.Time, log *slog.Logger) error {
	tempDir, err := os.MkdirTemp("", "ges-mini-micro-pdf-*")
	if err != nil {
		return fmt.Errorf("failed to create temp directory: %w", err)
	}
	defer os.RemoveAll(tempDir)

	excelPath := filepath.Join(tempDir, "ges-mini-micro.xlsx")
	if err := f.SaveAs(excelPath); err != nil {
		return fmt.Errorf("failed to save Excel file: %w", err)
	}

	pdfPath := filepath.Join(tempDir, "ges-mini-micro.pdf")

	cmd := exec.Command(
		"soffice",
		"--headless",
		"--language=ru-RU",
		"--convert-to", "pdf",
		"--outdir", tempDir,
		excelPath,
	)
	cmd.Env = append(os.Environ(),
		"LANG=ru_RU.UTF-8",
		"LC_ALL=ru_RU.UTF-8",
	)

	output, err := cmd.CombinedOutput()
	if err != nil {
		log.Error("LibreOffice conversion failed", slog.String("output", string(output)))
		return fmt.Errorf("failed to convert Excel to PDF: %w", err)
	}

	pdfData, err := os.ReadFile(pdfPath)
	if err != nil {
		return fmt.Errorf("failed to read PDF file: %w", err)
	}

	filename := fmt.Sprintf("GES-mini-micro-%s.pdf", date.Format("2006-01-02"))
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=\"%s\"", filename))
	w.Header().Set("Content-Length", fmt.Sprintf("%d", len(pdfData)))

	if _, err := w.Write(pdfData); err != nil {
		return fmt.Errorf("failed to write response: %w", err)
	}

	log.Info("generated GES mini/micro PDF export",
		slog.String("date", date.Format("2006-01-02")),
		slog.String("filename", filename),
	)

	return nil
}
