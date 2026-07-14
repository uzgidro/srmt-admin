package reservoirsummary

import (
	"context"
	"log/slog"

	"srmt-admin/internal/lib/dto"
	reservoirsummary "srmt-admin/internal/lib/model/reservoir-summary"
	"srmt-admin/internal/lib/service/reservoir/volume"
)

// ConfigLookup gives applyStaticFallbacks per-organization access to the
// reservoir_summary_config row. Returning ok=false means "no config row";
// callers treat that as defaults (modsnow_enabled=true, volume_source=static).
type ConfigLookup interface {
	Get(orgID int64) (reservoirsummary.ReservoirSummaryConfig, bool)
}

// MapConfigLookup is the obvious in-memory ConfigLookup keyed by org id.
type MapConfigLookup map[int64]reservoirsummary.ReservoirSummaryConfig

func (m MapConfigLookup) Get(orgID int64) (reservoirsummary.ReservoirSummaryConfig, bool) {
	v, ok := m[orgID]
	return v, ok
}

// applyStaticFallbacks mutates summaries in place: pulls income/release/level
// from the static.uz day-begin snapshot when DB values are zero, then resolves
// Volume.Current via the shared volume strategy (see internal/lib/service/
// reservoir/volume).
//
// Volume resolution always starts with the DB snapshot
// (reservoir_data.volume_mln_m3): if the operator typed a value for this day
// it wins over both sources — "what the operator entered must show in the
// report". The strategy switch only fires when the snapshot is zero
// (operator hasn't entered anything yet):
//
//   - "static" (default): static.uz Volume → curve → 0
//   - "level_volume":     curve → static.uz Volume → 0
//
// configs is also consulted to mask Modsnow.Current / Modsnow.YearAgo for any
// org whose ReservoirSummaryConfig has ModsnowEnabled=false. This is the
// JSON-side counterpart of the empty-modsnow-cell behaviour in the Excel
// generator: a reservoir with modsnow disabled should never expose stored
// modsnow values to the frontend regardless of what the SQL query returned.
func applyStaticFallbacks(
	ctx context.Context,
	log *slog.Logger,
	summaries []*reservoirsummary.ResponseModel,
	dataAtDayBegin map[int64]*dto.OrganizationWithData,
	curve volume.ByLevelByOrg,
	configs ConfigLookup,
) {
	isEdited := true
	for _, summary := range summaries {
		if summary.OrganizationID == nil {
			continue
		}

		// Modsnow masking is the first thing we do — it doesn't depend on
		// static.uz data and is cheap to short-circuit. ConfigLookup is
		// allowed to be nil (test helpers); treat that as "no override".
		if configs != nil {
			if cfg, ok := configs.Get(*summary.OrganizationID); ok && !cfg.ModsnowEnabled {
				summary.Modsnow.Current = 0
				summary.Modsnow.YearAgo = 0
			}
		}

		// static.uz snapshot is optional: a reservoir without an entry can still
		// have its Volume recomputed from a Level that's already in the DB.
		var staticData *dto.ReservoirData
		if val, ok := dataAtDayBegin[*summary.OrganizationID]; ok && val.Data != nil {
			staticData = val.Data
		}

		// Income/Release/Level fallbacks are independent of volume_source —
		// they're driven entirely by the static.uz snapshot and apply to both
		// strategies identically.
		if staticData != nil {
			if summary.Income.Current == 0 && staticData.AvgIncome != nil {
				summary.Income.Current = *staticData.AvgIncome
				summary.Income.IsEdited = &isEdited
			}
			if summary.Release.Current == 0 && staticData.AvgRelease != nil {
				summary.Release.Current = *staticData.AvgRelease
				summary.Release.IsEdited = &isEdited
			}
			if staticData.Level != nil && *staticData.Level != 0 && summary.Level.Current == 0 {
				summary.Level.Current = *staticData.Level
				summary.Level.IsEdited = &isEdited
			}
		}

		// Snapshot wins universally — operator's manual POST always surfaces,
		// and the row is left completely untouched (IsEdited stays nil).
		if summary.Volume.Current != 0 {
			continue
		}

		source := volume.SourceStatic
		if configs != nil {
			if cfg, ok := configs.Get(*summary.OrganizationID); ok && cfg.VolumeSource != "" {
				source = cfg.VolumeSource
			}
		}

		// snapshotVolume passed as 0 here: the non-zero case already returned
		// above, so Resolve only runs its source strategy.
		if v, ok := volume.Resolve(ctx, log, *summary.OrganizationID, summary.Level.Current, 0, staticData, curve, source); ok {
			summary.Volume.Current = v
			summary.Volume.IsEdited = &isEdited
		}
		// All sources empty → Volume stays 0 (the SQL default).
	}
}
