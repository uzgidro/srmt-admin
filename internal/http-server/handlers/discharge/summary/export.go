package summary

import (
	"bytes"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	resp "srmt-admin/internal/lib/api/response"
	"srmt-admin/internal/lib/logger/sl"
	"srmt-admin/internal/lib/model/discharge"

	"github.com/go-chi/chi/v5/middleware"
	"github.com/go-chi/render"
	"github.com/xuri/excelize/v2"
)

// maxExportMonths caps the export period: the monthly workbook template
// grows one column per month, so an unbounded period would produce an
// unreadable (and slow to render) sheet.
const maxExportMonths = 24

// SummaryExcelGenerator renders the monthly summary workbook from an
// assembled summary. Wave A's concrete
// *dischargesummary.Generator (internal/lib/service/excel/discharge-summary)
// satisfies this interface.
type SummaryExcelGenerator interface {
	GenerateExcel(sum *discharge.Summary) (*excelize.File, error)
}

// Export returns the handler for GET /discharges/summary/export — the
// idle-discharge summary as an xlsx workbook or its PDF rendering.
// Granularity is always "month" (the template is monthly); any granularity
// query parameter is ignored.
func Export(log *slog.Logger, getter SummaryGetter, gen SummaryExcelGenerator, loc *time.Location) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		const op = "handlers.discharge.summary.Export"
		log := log.With(
			slog.String("op", op),
			slog.String("request_id", middleware.GetReqID(r.Context())),
		)

		pq, ok := parsePeriodQuery(w, r, log, loc)
		if !ok {
			return
		}

		format := r.URL.Query().Get("format")
		if format == "" {
			format = "excel" // Default to excel
		}
		if format != "excel" && format != "pdf" {
			log.Warn("invalid format parameter", slog.String("format", format))
			render.Status(r, http.StatusBadRequest)
			render.JSON(w, r, resp.BadRequest("Invalid format parameter. Expected 'excel' or 'pdf'"))
			return
		}

		// The export is always monthly; count the month buckets the same way
		// buildSummary will (partial months count as whole buckets).
		months := len(bucketAxis(pq.fromT, pq.toExclusive, "month", loc))
		if months > maxExportMonths {
			log.Warn("period too long for monthly export", slog.Int("months", months))
			render.Status(r, http.StatusBadRequest)
			render.JSON(w, r, resp.BadRequest(fmt.Sprintf(
				"Period too long for monthly export: %d months (max %d)", months, maxExportMonths)))
			return
		}

		rows, err := getter.GetDischargeSummary(r.Context(), pq.fromT, pq.toExclusive, "month", loc)
		if err != nil {
			log.Error("failed to fetch discharge summary", sl.Err(err))
			render.Status(r, http.StatusInternalServerError)
			render.JSON(w, r, resp.InternalServerError("Failed to fetch discharge summary"))
			return
		}

		sum := buildSummary(rows, pq.fromStr, pq.toStr, "month", loc, pq.fromT, pq.toExclusive)

		excelFile, err := gen.GenerateExcel(&sum)
		if err != nil {
			log.Error("failed to generate Excel file", sl.Err(err))
			render.Status(r, http.StatusInternalServerError)
			render.JSON(w, r, resp.InternalServerError("Failed to generate Excel file"))
			return
		}
		defer excelFile.Close()

		if format == "excel" {
			var buf bytes.Buffer
			if err := excelFile.Write(&buf); err != nil {
				log.Error("failed to write Excel to buffer", sl.Err(err))
				render.Status(r, http.StatusInternalServerError)
				render.JSON(w, r, resp.InternalServerError("Failed to prepare Excel file"))
				return
			}

			filename := fmt.Sprintf("Холостые-сбросы-сводка-%s_%s.xlsx", pq.fromStr, pq.toStr)
			w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
			w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=\"%s\"", filename))
			w.Header().Set("Content-Length", fmt.Sprintf("%d", buf.Len()))

			if _, err := w.Write(buf.Bytes()); err != nil {
				log.Error("failed to write response", sl.Err(err))
				return
			}

			log.Info("successfully generated Excel summary export",
				slog.String("from", pq.fromStr),
				slog.String("to", pq.toStr),
				slog.Int("months", months),
				slog.Int("file_size", buf.Len()),
			)
		} else {
			if err := exportPDF(w, excelFile, pq.fromStr, pq.toStr, log); err != nil {
				log.Error("failed to export PDF", sl.Err(err))
				render.Status(r, http.StatusInternalServerError)
				render.JSON(w, r, resp.InternalServerError("Failed to convert to PDF"))
				return
			}

			log.Info("successfully generated PDF summary export",
				slog.String("from", pq.fromStr),
				slog.String("to", pq.toStr),
				slog.Int("months", months),
			)
		}
	}
}

// exportPDF converts the workbook to PDF using LibreOffice and streams it to
// the client (per-handler helper, same convention as the other exports).
func exportPDF(w http.ResponseWriter, excelFile *excelize.File, fromStr, toStr string, log *slog.Logger) error {
	// Create temporary directory for conversion
	tempDir, err := os.MkdirTemp("", "discharge-summary-pdf-*")
	if err != nil {
		return fmt.Errorf("failed to create temp directory: %w", err)
	}
	defer os.RemoveAll(tempDir)

	// Add page margins for the PDF conversion. The workbook is multi-sheet
	// (Hajm / Oqim / Quvvat) and soffice renders every sheet's print area,
	// so the margins must be set on ALL sheets, not just the first one.
	marginTop := 0.75
	marginBottom := 0.3
	marginLeft := 0.7
	marginRight := 0.7
	marginHeader := 0.3
	marginFooter := 0.0

	for _, sheet := range excelFile.GetSheetList() {
		if err := excelFile.SetPageMargins(sheet,
			&excelize.PageLayoutMarginsOptions{
				Top:    &marginTop,
				Bottom: &marginBottom,
				Left:   &marginLeft,
				Right:  &marginRight,
				Header: &marginHeader,
				Footer: &marginFooter,
			},
		); err != nil {
			return fmt.Errorf("failed to set page margins on sheet %q: %w", sheet, err)
		}
	}

	// Save Excel file temporarily with margins
	excelPath := filepath.Join(tempDir, "discharge-summary.xlsx")
	if err := excelFile.SaveAs(excelPath); err != nil {
		return fmt.Errorf("failed to save Excel file: %w", err)
	}

	// Convert Excel to PDF using LibreOffice
	pdfPath := filepath.Join(tempDir, "discharge-summary.pdf")

	cmd := exec.Command(
		"soffice",
		"--headless",
		"--convert-to", "pdf",
		"--outdir", tempDir,
		excelPath,
	)

	output, err := cmd.CombinedOutput()
	if err != nil {
		log.Error("LibreOffice conversion failed",
			slog.String("output", string(output)),
		)
		return fmt.Errorf("failed to convert Excel to PDF: %w", err)
	}

	// Read PDF file
	pdfData, err := os.ReadFile(pdfPath)
	if err != nil {
		return fmt.Errorf("failed to read PDF file: %w", err)
	}

	// Set headers for PDF download
	filename := fmt.Sprintf("Холостые-сбросы-сводка-%s_%s.pdf", fromStr, toStr)
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=\"%s\"", filename))
	w.Header().Set("Content-Length", fmt.Sprintf("%d", len(pdfData)))

	// Stream file to client
	if _, err := w.Write(pdfData); err != nil {
		return fmt.Errorf("failed to write response: %w", err)
	}

	return nil
}
