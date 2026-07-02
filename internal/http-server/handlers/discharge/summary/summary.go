package summary

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	resp "srmt-admin/internal/lib/api/response"
	"srmt-admin/internal/lib/logger/sl"
	"srmt-admin/internal/lib/model/discharge"

	"github.com/go-chi/chi/v5/middleware"
	"github.com/go-chi/render"
)

// maxDayGranularityDays caps the requested period for granularity=day: the
// dense (station × bucket) grid grows linearly with the day count, so a
// multi-year day-granularity request is rejected instead of hammering the DB.
const maxDayGranularityDays = 366

// SummaryGetter is the repository dependency: it returns the flat dense
// (station × bucket) grid for [from, toExclusive) with proportional bucket
// splitting done in SQL.
type SummaryGetter interface {
	GetDischargeSummary(ctx context.Context, from, toExclusive time.Time,
		granularity string, tz *time.Location) ([]discharge.SummaryRow, error)
}

// New returns the handler for GET /discharges/summary — idle-discharge
// volume, average loss intensity and lost generation bucketed by
// day/month/year over an arbitrary period.
func New(log *slog.Logger, getter SummaryGetter, loc *time.Location) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		const op = "handlers.discharge.summary.New"
		log := log.With(
			slog.String("op", op),
			slog.String("request_id", middleware.GetReqID(r.Context())),
		)

		q := r.URL.Query()

		fromStr := q.Get("from")
		if fromStr == "" {
			log.Warn("missing required 'from' parameter")
			render.Status(r, http.StatusBadRequest)
			render.JSON(w, r, resp.BadRequest("Missing required 'from' parameter (format: YYYY-MM-DD)"))
			return
		}
		toStr := q.Get("to")
		if toStr == "" {
			log.Warn("missing required 'to' parameter")
			render.Status(r, http.StatusBadRequest)
			render.JSON(w, r, resp.BadRequest("Missing required 'to' parameter (format: YYYY-MM-DD)"))
			return
		}

		granularity := q.Get("granularity")
		if granularity == "" {
			granularity = "month" // default
		}
		if granularity != "day" && granularity != "month" && granularity != "year" {
			log.Warn("invalid granularity parameter", slog.String("granularity", granularity))
			render.Status(r, http.StatusBadRequest)
			render.JSON(w, r, resp.BadRequest("Invalid granularity parameter. Expected 'day', 'month' or 'year'"))
			return
		}

		fromDate, err := time.ParseInLocation("2006-01-02", fromStr, loc)
		if err != nil {
			log.Warn("invalid 'from' date format", sl.Err(err), slog.String("from", fromStr))
			render.Status(r, http.StatusBadRequest)
			render.JSON(w, r, resp.BadRequest("Invalid 'from' date format. Expected YYYY-MM-DD"))
			return
		}
		toDate, err := time.ParseInLocation("2006-01-02", toStr, loc)
		if err != nil {
			log.Warn("invalid 'to' date format", sl.Err(err), slog.String("to", toStr))
			render.Status(r, http.StatusBadRequest)
			render.JSON(w, r, resp.BadRequest("Invalid 'to' date format. Expected YYYY-MM-DD"))
			return
		}
		if fromDate.After(toDate) {
			log.Warn("'from' is after 'to'", slog.String("from", fromStr), slog.String("to", toStr))
			render.Status(r, http.StatusBadRequest)
			render.JSON(w, r, resp.BadRequest("'from' must not be after 'to'"))
			return
		}

		// Period boundaries are CALENDAR midnights in loc (00:00), NOT the
		// operational-day 05:00 cutoff used by the daily discharge reports.
		// This is an explicit, user-confirmed product decision — the summary
		// buckets align with calendar days/months/years. Do not "fix" this
		// to 05:00; the expected ±5h divergence from the daily reports is
		// documented in docs/discharge-summary-api.md.
		fromT := time.Date(fromDate.Year(), fromDate.Month(), fromDate.Day(), 0, 0, 0, 0, loc)
		toExclusive := time.Date(toDate.Year(), toDate.Month(), toDate.Day(), 0, 0, 0, 0, loc).AddDate(0, 0, 1)

		if granularity == "day" {
			// Asia/Tashkent has no DST, so the division is exact.
			if days := int(toExclusive.Sub(fromT) / (24 * time.Hour)); days > maxDayGranularityDays {
				log.Warn("period too long for day granularity", slog.Int("days", days))
				render.Status(r, http.StatusBadRequest)
				render.JSON(w, r, resp.BadRequest(fmt.Sprintf(
					"Period too long for 'day' granularity: %d days (max %d)", days, maxDayGranularityDays)))
				return
			}
		}

		rows, err := getter.GetDischargeSummary(r.Context(), fromT, toExclusive, granularity, loc)
		if err != nil {
			log.Error("failed to fetch discharge summary", sl.Err(err))
			render.Status(r, http.StatusInternalServerError)
			render.JSON(w, r, resp.InternalServerError("Failed to fetch discharge summary"))
			return
		}

		summary := buildSummary(rows, fromStr, toStr, granularity, loc, fromT, toExclusive)

		log.Info("discharge summary generated",
			slog.String("from", fromStr),
			slog.String("to", toStr),
			slog.String("granularity", granularity),
			slog.Int("row_count", len(rows)),
			slog.Int("cascade_count", len(summary.Cascades)),
		)
		render.JSON(w, r, summary)
	}
}
