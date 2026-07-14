package reservoirautofill

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"srmt-admin/internal/lib/dto"
	reservoirdata "srmt-admin/internal/lib/model/reservoir-data"
	reservoirsummary "srmt-admin/internal/lib/model/reservoir-summary"
	"srmt-admin/internal/lib/optional"
)

func newTestLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

type mockFetcher struct {
	data map[int64]*dto.OrganizationWithData
	err  error
}

func (m *mockFetcher) FetchDataAtDayBegin(_ context.Context, _ string) (map[int64]*dto.OrganizationWithData, error) {
	return m.data, m.err
}

type mockConfigGetter struct {
	configs []reservoirsummary.ReservoirSummaryConfig
	err     error
}

func (m *mockConfigGetter) GetAllReservoirSummaryConfigs(_ context.Context) ([]reservoirsummary.ReservoirSummaryConfig, error) {
	return m.configs, m.err
}

type mockCurve struct {
	volume float64
	err    error
}

func (m *mockCurve) GetVolumeByLevelByOrg(_ context.Context, _ int64, _ float64) (float64, error) {
	return m.volume, m.err
}

type mockFiller struct {
	got    []reservoirdata.ReservoirDataItem
	userID int64
	err    error
	calls  int
}

func (m *mockFiller) FillEmptyReservoirData(_ context.Context, data []reservoirdata.ReservoirDataItem, userID int64) error {
	m.calls++
	m.got = data
	m.userID = userID
	return m.err
}

type mockSystemUser struct {
	id  int64
	err error
}

func (m *mockSystemUser) SystemUserID(_ context.Context) (int64, error) {
	return m.id, m.err
}

func ptr(v float64) *float64 { return &v }

func newService(f *mockFetcher, c *mockConfigGetter, cv *mockCurve, fl *mockFiller, su *mockSystemUser) *Service {
	return NewService(f, c, cv, fl, su, time.UTC, newTestLogger())
}

// income/release/level come straight from the static.uz day-begin snapshot;
// volume follows the volume_source strategy. All go to FillEmptyReservoirData
// under the system user id.
func TestRun_FillsRawFieldsFromSnapshot(t *testing.T) {
	orgID := int64(7)
	f := &mockFetcher{data: map[int64]*dto.OrganizationWithData{
		orgID: {OrganizationID: orgID, Data: &dto.ReservoirData{
			AvgIncome:  ptr(11),
			AvgRelease: ptr(22),
			Level:      ptr(88),
			Volume:     ptr(555),
		}},
	}}
	c := &mockConfigGetter{configs: []reservoirsummary.ReservoirSummaryConfig{
		{OrganizationID: orgID, VolumeSource: "static"},
	}}
	fl := &mockFiller{}
	su := &mockSystemUser{id: 99}

	newService(f, c, &mockCurve{}, fl, su).Run(context.Background(), "2026-07-15")

	if fl.calls != 1 || len(fl.got) != 1 {
		t.Fatalf("want 1 fill call with 1 item, got calls=%d items=%d", fl.calls, len(fl.got))
	}
	if fl.userID != 99 {
		t.Errorf("userID: want 99 (system user), got %d", fl.userID)
	}
	item := fl.got[0]
	if item.OrganizationID != orgID || item.Date != "2026-07-15" {
		t.Errorf("wrong org/date: %+v", item)
	}
	assertOptional(t, "income", item.Income, 11)
	assertOptional(t, "release", item.Release, 22)
	assertOptional(t, "level", item.Level, 88)
	assertOptional(t, "volume", item.Volume, 555) // static source → static.uz volume
}

// level_volume org with zero static volume → volume comes from the curve.
func TestRun_LevelVolumeUsesCurve(t *testing.T) {
	orgID := int64(7)
	f := &mockFetcher{data: map[int64]*dto.OrganizationWithData{
		orgID: {OrganizationID: orgID, Data: &dto.ReservoirData{
			Level:  ptr(200),
			Volume: nil, // no static.uz volume
		}},
	}}
	c := &mockConfigGetter{configs: []reservoirsummary.ReservoirSummaryConfig{
		{OrganizationID: orgID, VolumeSource: "level_volume"},
	}}
	fl := &mockFiller{}

	newService(f, c, &mockCurve{volume: 333}, fl, &mockSystemUser{id: 1}).Run(context.Background(), "2026-07-15")

	if len(fl.got) != 1 {
		t.Fatalf("want 1 item, got %d", len(fl.got))
	}
	assertOptional(t, "volume", fl.got[0].Volume, 333) // from curve
}

// total_income_volume must NEVER be set — the DB computes the running inflow.
func TestRun_NeverSetsTotalIncomeVolume(t *testing.T) {
	orgID := int64(7)
	f := &mockFetcher{data: map[int64]*dto.OrganizationWithData{
		orgID: {OrganizationID: orgID, Data: &dto.ReservoirData{AvgIncome: ptr(11)}},
	}}
	c := &mockConfigGetter{configs: []reservoirsummary.ReservoirSummaryConfig{{OrganizationID: orgID}}}
	fl := &mockFiller{}

	newService(f, c, &mockCurve{}, fl, &mockSystemUser{id: 1}).Run(context.Background(), "2026-07-15")

	if len(fl.got) != 1 {
		t.Fatalf("want 1 item, got %d", len(fl.got))
	}
	if fl.got[0].TotalIncomeVolume.Set || fl.got[0].TotalIncomeVolumePrevYear.Set {
		t.Errorf("total_income_volume* must never be Set; got %+v", fl.got[0])
	}
}

// A static.uz fetch failure aborts the run cleanly — nothing is written.
func TestRun_NoFillWhenFetchFails(t *testing.T) {
	f := &mockFetcher{err: errors.New("static.uz down")}
	c := &mockConfigGetter{}
	fl := &mockFiller{}

	newService(f, c, &mockCurve{}, fl, &mockSystemUser{id: 1}).Run(context.Background(), "2026-07-15")

	if fl.calls != 0 {
		t.Errorf("must not write when fetch failed; got %d calls", fl.calls)
	}
}

// An org present in the snapshot but absent from config is skipped (whitelist).
func TestRun_SkipsOrgNotInConfig(t *testing.T) {
	f := &mockFetcher{data: map[int64]*dto.OrganizationWithData{
		7: {OrganizationID: 7, Data: &dto.ReservoirData{AvgIncome: ptr(11)}},
	}}
	c := &mockConfigGetter{configs: []reservoirsummary.ReservoirSummaryConfig{
		{OrganizationID: 999}, // different org
	}}
	fl := &mockFiller{}

	newService(f, c, &mockCurve{}, fl, &mockSystemUser{id: 1}).Run(context.Background(), "2026-07-15")

	if len(fl.got) != 0 {
		t.Errorf("org not in config must be skipped; got %d items", len(fl.got))
	}
}

// StartScheduler must exit promptly when the context is cancelled.
func TestStartScheduler_ContextCancel(t *testing.T) {
	svc := newService(&mockFetcher{}, &mockConfigGetter{}, &mockCurve{}, &mockFiller{}, &mockSystemUser{id: 1})

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		svc.StartScheduler(ctx)
		close(done)
	}()

	cancel()

	select {
	case <-done:
		// exited as expected
	case <-time.After(5 * time.Second):
		t.Fatal("scheduler goroutine did not exit after context cancellation")
	}
}

func assertOptional(t *testing.T, name string, o optional.Optional[float64], want float64) {
	t.Helper()
	if !o.Set || o.Value == nil {
		t.Errorf("%s: expected Set with value %v, got Set=%v Value=%v", name, want, o.Set, o.Value)
		return
	}
	if *o.Value != want {
		t.Errorf("%s: want %v, got %v", name, want, *o.Value)
	}
}
