// Package volume holds the per-organization reservoir volume-resolution
// strategy shared by the read path (reservoir-summary handler) and the
// background autofill service. It is HTTP-independent so both layers can reuse
// it without duplicating the static.uz-vs-curve logic.
package volume

import (
	"context"
	"errors"
	"log/slog"

	"srmt-admin/internal/lib/dto"
	"srmt-admin/internal/lib/logger/sl"
	"srmt-admin/internal/storage"
)

// Supported values for ReservoirSummaryConfig.VolumeSource. Defined here so
// the strategy switch and every caller agree on the exact strings — drift
// would silently send writes through that the CHECK constraint rejects.
const (
	SourceStatic      = "static"
	SourceLevelVolume = "level_volume"
)

// ByLevelByOrg is the slice of the repo needed to recompute reservoir volume
// from the configured level→volume curve. Satisfied by *repo.Repo.
type ByLevelByOrg interface {
	GetVolumeByLevelByOrg(ctx context.Context, orgID int64, level float64) (float64, error)
}

// Resolve is the per-organization volume strategy. It returns (value, true)
// when a volume was resolved and (0, false) when the caller should keep
// whatever it had.
//
//   - snapshotVolume != 0 (operator typed a value): returns (snapshotVolume,
//     true) and never consults either source — the manual entry always wins.
//   - snapshotVolume == 0: runs the configured strategy, symmetric in both
//     directions — try the primary source, then the other, then (0, false):
//     "static" (default):   static.uz Volume → curve
//     "level_volume":       curve → static.uz Volume
//
// Empty/unknown source degrades to "static".
func Resolve(
	ctx context.Context,
	log *slog.Logger,
	orgID int64,
	level float64,
	snapshotVolume float64,
	staticData *dto.ReservoirData,
	curve ByLevelByOrg,
	source string,
) (float64, bool) {
	// Snapshot wins universally — operator's manual POST always surfaces.
	if snapshotVolume != 0 {
		return snapshotVolume, true
	}

	var primary, fallback provider
	switch source {
	case SourceLevelVolume:
		primary = curveProvider{ctx: ctx, log: log, curve: curve}
		fallback = staticUzProvider{data: staticData}
	default: // SourceStatic + unknown values
		primary = staticUzProvider{data: staticData}
		fallback = curveProvider{ctx: ctx, log: log, curve: curve}
	}

	if v, ok := primary.volume(orgID, level); ok {
		return v, true
	}
	if v, ok := fallback.volume(orgID, level); ok {
		return v, true
	}
	return 0, false
}

// FromLevel asks the repo for the interpolated volume at the given level for
// the organization. Returns (value, true) on success. Returns (0, false) if
// there is no curve for this org, the level falls outside it, or any other
// error occurs — all three cases are treated as "fall back to whatever the
// caller had before". Out-of-range and unexpected errors are logged at
// warn/error; not-configured is silent because it is the expected state for
// any reservoir we have not calibrated yet.
func FromLevel(ctx context.Context, log *slog.Logger, repo ByLevelByOrg, orgID int64, level float64) (float64, bool) {
	v, err := repo.GetVolumeByLevelByOrg(ctx, orgID, level)
	if err == nil {
		return v, true
	}
	if errors.Is(err, storage.ErrLevelVolumeNotConfigured) {
		return 0, false
	}
	if errors.Is(err, storage.ErrLevelOutOfCurveRange) {
		log.Warn("level outside level_volume curve range",
			slog.Int64("organization_id", orgID),
			slog.Float64("level", level),
		)
		return 0, false
	}
	log.Error("failed to compute volume from level",
		sl.Err(err),
		slog.Int64("organization_id", orgID),
		slog.Float64("level", level),
	)
	return 0, false
}

// provider abstracts the two sources of volume so the strategy switch can
// compose them without duplicating per-source error handling.
type provider interface {
	volume(orgID int64, level float64) (float64, bool)
}

type staticUzProvider struct {
	data *dto.ReservoirData
}

func (s staticUzProvider) volume(_ int64, _ float64) (float64, bool) {
	if s.data == nil || s.data.Volume == nil || *s.data.Volume == 0 {
		return 0, false
	}
	return *s.data.Volume, true
}

type curveProvider struct {
	ctx   context.Context
	log   *slog.Logger
	curve ByLevelByOrg
}

func (c curveProvider) volume(orgID int64, level float64) (float64, bool) {
	if level == 0 {
		return 0, false
	}
	return FromLevel(c.ctx, c.log, c.curve, orgID, level)
}
