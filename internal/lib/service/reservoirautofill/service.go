// Package reservoirautofill fills empty reservoir_data cells with the static.uz
// day-begin snapshot, so days an operator forgot to save still land in the DB
// (and thus in reports and history) instead of staying blank. It never
// overwrites operator input — the fill-only-empty guarantee lives in the repo
// layer (FillEmptyReservoirData).
package reservoirautofill

import (
	"context"
	"log/slog"
	"time"

	"srmt-admin/internal/lib/dto"
	reservoirdata "srmt-admin/internal/lib/model/reservoir-data"
	reservoirsummary "srmt-admin/internal/lib/model/reservoir-summary"
	"srmt-admin/internal/lib/optional"
	"srmt-admin/internal/lib/service/reservoir/volume"
)

// StaticFetcher returns the static.uz day-begin (00:00) snapshot for date.
type StaticFetcher interface {
	FetchDataAtDayBegin(ctx context.Context, date string) (map[int64]*dto.OrganizationWithData, error)
}

// ConfigGetter yields the per-org reservoir_summary_config rows. It doubles as
// the whitelist: only orgs present here are written.
type ConfigGetter interface {
	GetAllReservoirSummaryConfigs(ctx context.Context) ([]reservoirsummary.ReservoirSummaryConfig, error)
}

// Filler persists automatic reservoir data, filling only empty cells.
type Filler interface {
	FillEmptyReservoirData(ctx context.Context, data []reservoirdata.ReservoirDataItem, userID int64) error
}

// SystemUserProvider returns the id of the user that owns automatic writes.
type SystemUserProvider interface {
	SystemUserID(ctx context.Context) (int64, error)
}

// Service fills empty reservoir_data from static.uz on a daily schedule.
type Service struct {
	fetcher StaticFetcher
	configs ConfigGetter
	curve   volume.ByLevelByOrg
	filler  Filler
	sysUser SystemUserProvider
	loc     *time.Location
	log     *slog.Logger
	runHour int
}

// NewService builds the autofill service. runHour matches dayrotation (04:00
// Tashkent): the 00:00 snapshot has settled by then and it aligns with how the
// read path reads the day.
func NewService(
	fetcher StaticFetcher,
	configs ConfigGetter,
	curve volume.ByLevelByOrg,
	filler Filler,
	sysUser SystemUserProvider,
	loc *time.Location,
	log *slog.Logger,
) *Service {
	return &Service{
		fetcher: fetcher,
		configs: configs,
		curve:   curve,
		filler:  filler,
		sysUser: sysUser,
		loc:     loc,
		log:     log.With(slog.String("service", "reservoirautofill")),
		runHour: 4, // run at 04:00 Tashkent, like dayrotation
	}
}

// StartScheduler runs the autofill daily at runHour (04:00 Tashkent). It fills
// the current day — the same day the read path reads for that date. Blocks
// until ctx is cancelled. Mirrors dayrotation.StartScheduler.
func (s *Service) StartScheduler(ctx context.Context) {
	for {
		now := time.Now().In(s.loc)
		next := time.Date(now.Year(), now.Month(), now.Day(), s.runHour, 0, 0, 0, s.loc)
		if !next.After(now) {
			next = next.Add(24 * time.Hour)
		}
		wait := next.Sub(now)

		s.log.Info("next reservoir autofill scheduled",
			slog.String("run_at", next.Format(time.RFC3339)),
			slog.Duration("in", wait))

		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			s.log.Info("reservoir autofill scheduler stopped")
			return
		case <-timer.C:
			date := next.Format("2006-01-02")
			s.Run(ctx, date)
		}
	}
}

// Run fills empty reservoir_data for the given date (YYYY-MM-DD) from the
// static.uz snapshot. Errors are logged and abort the cycle; they never panic.
func (s *Service) Run(ctx context.Context, date string) {
	s.log.Info("starting reservoir autofill", slog.String("date", date))

	snapshot, err := s.fetcher.FetchDataAtDayBegin(ctx, date)
	if err != nil {
		s.log.Error("failed to fetch static.uz snapshot", slog.String("error", err.Error()))
		return
	}
	if len(snapshot) == 0 {
		s.log.Info("static.uz snapshot empty, nothing to fill", slog.String("date", date))
		return
	}

	configs, err := s.configs.GetAllReservoirSummaryConfigs(ctx)
	if err != nil {
		s.log.Error("failed to load reservoir_summary_config", slog.String("error", err.Error()))
		return
	}
	// Whitelist + volume_source lookup keyed by org id.
	sourceByOrg := make(map[int64]string, len(configs))
	for _, c := range configs {
		sourceByOrg[c.OrganizationID] = c.VolumeSource
	}

	userID, err := s.sysUser.SystemUserID(ctx)
	if err != nil {
		s.log.Error("failed to resolve system user id", slog.String("error", err.Error()))
		return
	}

	items := s.buildItems(ctx, date, snapshot, sourceByOrg)
	if len(items) == 0 {
		s.log.Info("nothing to autofill after building items", slog.String("date", date))
		return
	}

	if err := s.filler.FillEmptyReservoirData(ctx, items, userID); err != nil {
		s.log.Error("failed to fill reservoir data", slog.String("error", err.Error()))
		return
	}

	s.log.Info("reservoir autofill completed",
		slog.String("date", date),
		slog.Int("orgs_filled", len(items)),
	)
}

// buildItems turns the static.uz snapshot into fill items, one per configured
// org that has data. Only income/release/level/volume are set;
// total_income_volume* is left untouched so the DB keeps computing the running
// inflow itself.
func (s *Service) buildItems(
	ctx context.Context,
	date string,
	snapshot map[int64]*dto.OrganizationWithData,
	sourceByOrg map[int64]string,
) []reservoirdata.ReservoirDataItem {
	items := make([]reservoirdata.ReservoirDataItem, 0, len(snapshot))

	for orgID, owd := range snapshot {
		// Whitelist: skip orgs not configured for the report.
		source, ok := sourceByOrg[orgID]
		if !ok {
			continue
		}
		if owd == nil || owd.Data == nil {
			continue
		}
		data := owd.Data

		item := reservoirdata.ReservoirDataItem{
			OrganizationID: orgID,
			Date:           date,
		}

		if data.AvgIncome != nil {
			item.Income = setFloat(*data.AvgIncome)
		}
		if data.AvgRelease != nil {
			item.Release = setFloat(*data.AvgRelease)
		}
		if data.Level != nil {
			item.Level = setFloat(*data.Level)
		}

		// Volume follows the shared strategy. snapshotVolume=0 so Resolve runs
		// the source strategy (static.uz vs curve) rather than short-circuiting.
		var level float64
		if data.Level != nil {
			level = *data.Level
		}
		if v, ok := volume.Resolve(ctx, s.log, orgID, level, 0, data, s.curve, source); ok {
			item.Volume = setFloat(v)
		}

		items = append(items, item)
	}

	return items
}

func setFloat(v float64) optional.Optional[float64] {
	return optional.Optional[float64]{Value: &v, Set: true}
}
