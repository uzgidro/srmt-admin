package volume

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"

	"srmt-admin/internal/lib/dto"
	"srmt-admin/internal/storage"
)

type mockCurveRepo struct {
	calls  []curveCall
	volume float64
	err    error
}

type curveCall struct {
	orgID int64
	level float64
}

func (m *mockCurveRepo) GetVolumeByLevelByOrg(_ context.Context, orgID int64, level float64) (float64, error) {
	m.calls = append(m.calls, curveCall{orgID: orgID, level: level})
	return m.volume, m.err
}

func newTestLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// --- FromLevel ---

func TestFromLevel_OK(t *testing.T) {
	repo := &mockCurveRepo{volume: 100.0}
	got, ok := FromLevel(context.Background(), newTestLogger(), repo, 96, 200.5)
	if !ok || got != 100.0 {
		t.Fatalf("want (100,true), got (%v,%v)", got, ok)
	}
	if len(repo.calls) != 1 || repo.calls[0].orgID != 96 || repo.calls[0].level != 200.5 {
		t.Errorf("unexpected calls: %+v", repo.calls)
	}
}

func TestFromLevel_NotConfigured(t *testing.T) {
	repo := &mockCurveRepo{err: storage.ErrLevelVolumeNotConfigured}
	got, ok := FromLevel(context.Background(), newTestLogger(), repo, 96, 200.0)
	if ok || got != 0 {
		t.Errorf("want (0,false) on not-configured, got (%v,%v)", got, ok)
	}
}

func TestFromLevel_OutOfRange(t *testing.T) {
	repo := &mockCurveRepo{err: storage.ErrLevelOutOfCurveRange}
	got, ok := FromLevel(context.Background(), newTestLogger(), repo, 96, 999.0)
	if ok || got != 0 {
		t.Errorf("want (0,false) on out-of-range, got (%v,%v)", got, ok)
	}
}

func TestFromLevel_OtherError(t *testing.T) {
	repo := &mockCurveRepo{err: errors.New("db down")}
	got, ok := FromLevel(context.Background(), newTestLogger(), repo, 96, 200.0)
	if ok || got != 0 {
		t.Errorf("want (0,false) on generic error, got (%v,%v)", got, ok)
	}
}

// --- Resolve ---

func TestResolve_SnapshotWins(t *testing.T) {
	staticVolume := 999.0
	staticData := &dto.ReservoirData{Volume: &staticVolume}
	curve := &mockCurveRepo{volume: 150}

	got, ok := Resolve(context.Background(), newTestLogger(), 42, 200, 100, staticData, curve, SourceStatic)

	if !ok || got != 100 {
		t.Errorf("want (100,true) when snapshot non-zero, got (%v,%v)", got, ok)
	}
	if len(curve.calls) != 0 {
		t.Errorf("curve must not be queried when snapshot non-zero; got %+v", curve.calls)
	}
}

func TestResolve_Static_StaticUzBeatsCurve(t *testing.T) {
	staticVolume := 999.0
	staticData := &dto.ReservoirData{Volume: &staticVolume}
	curve := &mockCurveRepo{volume: 150} // has an answer; must be ignored

	got, ok := Resolve(context.Background(), newTestLogger(), 42, 200, 0, staticData, curve, SourceStatic)

	if !ok || got != staticVolume {
		t.Errorf("want (%v,true) under static, got (%v,%v)", staticVolume, got, ok)
	}
}

func TestResolve_Static_CurveFallbackWhenStaticUzAbsent(t *testing.T) {
	curve := &mockCurveRepo{volume: 150}

	got, ok := Resolve(context.Background(), newTestLogger(), 42, 200, 0, nil, curve, SourceStatic)

	if !ok || got != 150 {
		t.Errorf("want (150,true) curve fallback, got (%v,%v)", got, ok)
	}
}

func TestResolve_LevelVolume_CurveWins(t *testing.T) {
	staticVolume := 999.0
	staticData := &dto.ReservoirData{Volume: &staticVolume}
	curve := &mockCurveRepo{volume: 150}

	got, ok := Resolve(context.Background(), newTestLogger(), 42, 200, 0, staticData, curve, SourceLevelVolume)

	if !ok || got != 150 {
		t.Errorf("want (150,true) under level_volume, got (%v,%v)", got, ok)
	}
}

func TestResolve_LevelVolume_StaticUzFallbackWhenCurveMissing(t *testing.T) {
	staticVolume := 999.0
	staticData := &dto.ReservoirData{Volume: &staticVolume}
	curve := &mockCurveRepo{err: storage.ErrLevelVolumeNotConfigured}

	got, ok := Resolve(context.Background(), newTestLogger(), 42, 200, 0, staticData, curve, SourceLevelVolume)

	if !ok || got != staticVolume {
		t.Errorf("want (%v,true) static.uz fallback, got (%v,%v)", staticVolume, got, ok)
	}
}

func TestResolve_StaysZeroWhenAllSourcesEmpty(t *testing.T) {
	curve := &mockCurveRepo{err: storage.ErrLevelVolumeNotConfigured}

	got, ok := Resolve(context.Background(), newTestLogger(), 42, 200, 0, nil, curve, SourceStatic)

	if ok || got != 0 {
		t.Errorf("want (0,false) when no source, got (%v,%v)", got, ok)
	}
}

func TestResolve_UnknownSourceTreatedAsStatic(t *testing.T) {
	staticVolume := 999.0
	staticData := &dto.ReservoirData{Volume: &staticVolume}
	curve := &mockCurveRepo{volume: 150}

	got, ok := Resolve(context.Background(), newTestLogger(), 42, 200, 0, staticData, curve, "bogus")

	if !ok || got != staticVolume {
		t.Errorf("want (%v,true) unknown source→static, got (%v,%v)", staticVolume, got, ok)
	}
}
