package gesreport

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/xuri/excelize/v2"

	mwauth "srmt-admin/internal/http-server/middleware/auth"
	model "srmt-admin/internal/lib/model/ges-report"
	minimicro "srmt-admin/internal/lib/service/excel/mini-micro"
	"srmt-admin/internal/storage"
	"srmt-admin/internal/token"
)

// --- mocks specific to the mini/micro export handler ---
//
// mockReportBuilder, mockPlanGetter, mockOrgTypesGetter and mockTokenVerifier
// are already declared in the package (export_test.go / upsert_partial_test.go)
// and are reused here.

type mockGESConfigGetter struct {
	configs []model.Config
	err     error
}

func (m *mockGESConfigGetter) GetAllGESConfigs(_ context.Context) ([]model.Config, error) {
	return m.configs, m.err
}

// minimicroGenFunc is a tiny functional mock for MiniMicroExcelGenerator that
// records the params passed to GenerateExcel. It never touches the real
// minimicro generator. On happy path it returns a fresh empty file.
type minimicroGenFunc struct {
	captured *minimicro.ExcelParams
	file     *excelize.File
	err      error
}

func (m *minimicroGenFunc) GenerateExcel(p minimicro.ExcelParams) (*excelize.File, error) {
	captured := p
	m.captured = &captured
	if m.err != nil {
		return nil, m.err
	}
	if m.file != nil {
		return m.file, nil
	}
	return excelize.NewFile(), nil
}

// --- helpers ---

func mmConfigs(orders map[int64]int) []model.Config {
	out := make([]model.Config, 0, len(orders))
	for org, so := range orders {
		out = append(out, model.Config{OrganizationID: org, SortOrder: so})
	}
	return out
}

func setupMiniMicroRouter(
	t *testing.T,
	builder *mockReportBuilder,
	planGetter *mockPlanGetter,
	orgTypes *mockOrgTypesGetter,
	configGetter *mockGESConfigGetter,
	gen MiniMicroExcelGenerator,
) http.Handler {
	t.Helper()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	verifier := &mockTokenVerifier{claims: &token.Claims{
		UserID:          1,
		ContactID:       1,
		OrganizationIDs: []int64{1},
		Roles:           []string{"sc"},
	}}
	loc, _ := time.LoadLocation("Asia/Tashkent")

	r := chi.NewRouter()
	r.Use(mwauth.Authenticator(verifier))
	r.Get("/mini-micro/export", ExportMiniMicro(logger, builder, planGetter, orgTypes, configGetter, gen, loc))
	return r
}

func doMiniMicroGET(t *testing.T, h http.Handler, query string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/mini-micro/export?"+query, nil)
	req.Header.Set("Authorization", "Bearer faketoken")
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	return rr
}

// --- param validation ---

func TestExportMiniMicro_MissingDate(t *testing.T) {
	gen := &minimicroGenFunc{}
	h := setupMiniMicroRouter(t,
		&mockReportBuilder{report: testDailyReport()},
		&mockPlanGetter{plans: testPlans()},
		&mockOrgTypesGetter{types: testOrgTypes()},
		&mockGESConfigGetter{},
		gen,
	)
	rr := doMiniMicroGET(t, h, "format=excel")
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("status: got %d, want 400. body=%s", rr.Code, rr.Body.String())
	}
}

func TestExportMiniMicro_InvalidDate(t *testing.T) {
	gen := &minimicroGenFunc{}
	h := setupMiniMicroRouter(t,
		&mockReportBuilder{report: testDailyReport()},
		&mockPlanGetter{plans: testPlans()},
		&mockOrgTypesGetter{types: testOrgTypes()},
		&mockGESConfigGetter{},
		gen,
	)
	rr := doMiniMicroGET(t, h, "date=not-a-date")
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("status: got %d, want 400. body=%s", rr.Code, rr.Body.String())
	}
}

func TestExportMiniMicro_InvalidFormat(t *testing.T) {
	gen := &minimicroGenFunc{}
	h := setupMiniMicroRouter(t,
		&mockReportBuilder{report: testDailyReport()},
		&mockPlanGetter{plans: testPlans()},
		&mockOrgTypesGetter{types: testOrgTypes()},
		&mockGESConfigGetter{},
		gen,
	)
	rr := doMiniMicroGET(t, h, "date=2026-04-16&format=csv")
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("status: got %d, want 400. body=%s", rr.Code, rr.Body.String())
	}
}

func TestExportMiniMicro_DefaultFormatExcel(t *testing.T) {
	gen := &minimicroGenFunc{}
	h := setupMiniMicroRouter(t,
		&mockReportBuilder{report: testDailyReport()},
		&mockPlanGetter{plans: testPlans()},
		&mockOrgTypesGetter{types: testOrgTypes()},
		&mockGESConfigGetter{},
		gen,
	)
	// No format param -> defaults to excel -> 200 xlsx.
	rr := doMiniMicroGET(t, h, "date=2026-04-16")
	if rr.Code != http.StatusOK {
		t.Fatalf("status: got %d, want 200. body=%s", rr.Code, rr.Body.String())
	}
	ct := rr.Header().Get("Content-Type")
	want := "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
	if ct != want {
		t.Errorf("Content-Type: got %q, want %q", ct, want)
	}
}

// --- upstream errors ---

func TestExportMiniMicro_ReportNotFound(t *testing.T) {
	gen := &minimicroGenFunc{}
	h := setupMiniMicroRouter(t,
		&mockReportBuilder{err: storage.ErrNotFound},
		&mockPlanGetter{plans: testPlans()},
		&mockOrgTypesGetter{types: testOrgTypes()},
		&mockGESConfigGetter{},
		gen,
	)
	rr := doMiniMicroGET(t, h, "date=2026-04-16")
	if rr.Code != http.StatusNotFound {
		t.Fatalf("status: got %d, want 404. body=%s", rr.Code, rr.Body.String())
	}
	if gen.captured != nil {
		t.Error("generator must not be called when report build fails")
	}
}

func TestExportMiniMicro_ReportGenericError(t *testing.T) {
	gen := &minimicroGenFunc{}
	h := setupMiniMicroRouter(t,
		&mockReportBuilder{err: errors.New("boom")},
		&mockPlanGetter{plans: testPlans()},
		&mockOrgTypesGetter{types: testOrgTypes()},
		&mockGESConfigGetter{},
		gen,
	)
	rr := doMiniMicroGET(t, h, "date=2026-04-16")
	if rr.Code != http.StatusInternalServerError {
		t.Fatalf("status: got %d, want 500. body=%s", rr.Code, rr.Body.String())
	}
}

func TestExportMiniMicro_PlanGetterError(t *testing.T) {
	gen := &minimicroGenFunc{}
	h := setupMiniMicroRouter(t,
		&mockReportBuilder{report: testDailyReport()},
		&mockPlanGetter{err: errors.New("plan boom")},
		&mockOrgTypesGetter{types: testOrgTypes()},
		&mockGESConfigGetter{},
		gen,
	)
	rr := doMiniMicroGET(t, h, "date=2026-04-16")
	if rr.Code != http.StatusInternalServerError {
		t.Fatalf("status: got %d, want 500. body=%s", rr.Code, rr.Body.String())
	}
}

func TestExportMiniMicro_TypesGetterError(t *testing.T) {
	gen := &minimicroGenFunc{}
	h := setupMiniMicroRouter(t,
		&mockReportBuilder{report: testDailyReport()},
		&mockPlanGetter{plans: testPlans()},
		&mockOrgTypesGetter{err: errors.New("types boom")},
		&mockGESConfigGetter{},
		gen,
	)
	rr := doMiniMicroGET(t, h, "date=2026-04-16")
	if rr.Code != http.StatusInternalServerError {
		t.Fatalf("status: got %d, want 500. body=%s", rr.Code, rr.Body.String())
	}
}

func TestExportMiniMicro_ConfigGetterError(t *testing.T) {
	gen := &minimicroGenFunc{}
	h := setupMiniMicroRouter(t,
		&mockReportBuilder{report: testDailyReport()},
		&mockPlanGetter{plans: testPlans()},
		&mockOrgTypesGetter{types: testOrgTypes()},
		&mockGESConfigGetter{err: errors.New("config boom")},
		gen,
	)
	rr := doMiniMicroGET(t, h, "date=2026-04-16")
	if rr.Code != http.StatusInternalServerError {
		t.Fatalf("status: got %d, want 500. body=%s", rr.Code, rr.Body.String())
	}
}

func TestExportMiniMicro_GeneratorError(t *testing.T) {
	gen := &minimicroGenFunc{err: errors.New("gen boom")}
	h := setupMiniMicroRouter(t,
		&mockReportBuilder{report: testDailyReport()},
		&mockPlanGetter{plans: testPlans()},
		&mockOrgTypesGetter{types: testOrgTypes()},
		&mockGESConfigGetter{},
		gen,
	)
	rr := doMiniMicroGET(t, h, "date=2026-04-16")
	if rr.Code != http.StatusInternalServerError {
		t.Fatalf("status: got %d, want 500. body=%s", rr.Code, rr.Body.String())
	}
}

// --- classification (case 5) ---

// classifyReport returns a report with four stations that carry distinct
// org-type sets so the handler's micro>mini>skip classification can be
// exercised.
func classifyReport() *model.DailyReport {
	return &model.DailyReport{
		Date: "2026-07-04",
		Cascades: []model.CascadeReport{
			{
				CascadeID:   1,
				CascadeName: "Cascade 1",
				Stations: []model.StationReport{
					{OrganizationID: 10, Name: "GES station"},        // ["ges"] -> skip
					{OrganizationID: 20, Name: "Mini station"},       // ["mini"] -> Mini
					{OrganizationID: 30, Name: "Micro station"},      // ["micro"] -> Micro
					{OrganizationID: 40, Name: "Mini+Micro station"}, // ["mini","micro"] -> Micro (priority)
				},
			},
		},
	}
}

func classifyTypes() map[int64][]string {
	return map[int64][]string{
		10: {"ges"},
		20: {"mini"},
		30: {"micro"},
		40: {"mini", "micro"},
	}
}

func TestExportMiniMicro_Classification(t *testing.T) {
	gen := &minimicroGenFunc{}
	h := setupMiniMicroRouter(t,
		&mockReportBuilder{report: classifyReport()},
		&mockPlanGetter{plans: nil},
		&mockOrgTypesGetter{types: classifyTypes()},
		&mockGESConfigGetter{configs: mmConfigs(map[int64]int{10: 0, 20: 0, 30: 0, 40: 1})},
		gen,
	)
	rr := doMiniMicroGET(t, h, "date=2026-07-04")
	if rr.Code != http.StatusOK {
		t.Fatalf("status: got %d, want 200. body=%s", rr.Code, rr.Body.String())
	}
	if gen.captured == nil {
		t.Fatal("generator not called")
	}
	p := gen.captured

	if len(p.Mini) != 1 {
		t.Fatalf("Mini len: got %d, want 1 (%+v)", len(p.Mini), mmNames(p.Mini))
	}
	if p.Mini[0].Report.OrganizationID != 20 {
		t.Errorf("Mini[0] org: got %d, want 20", p.Mini[0].Report.OrganizationID)
	}
	if len(p.Micro) != 2 {
		t.Fatalf("Micro len: got %d, want 2 (%+v)", len(p.Micro), mmNames(p.Micro))
	}
	// micro (30) and mini+micro (40) both in Micro; ges (10) absent everywhere.
	microOrgs := map[int64]bool{}
	for _, s := range p.Micro {
		microOrgs[s.Report.OrganizationID] = true
	}
	if !microOrgs[30] || !microOrgs[40] {
		t.Errorf("Micro should contain 30 and 40, got %v", microOrgs)
	}
	for _, s := range p.Mini {
		if s.Report.OrganizationID == 10 {
			t.Error("ges station 10 leaked into Mini")
		}
	}
	if microOrgs[10] {
		t.Error("ges station 10 leaked into Micro")
	}
}

func mmNames(ss []minimicro.Station) []string {
	out := make([]string, 0, len(ss))
	for _, s := range ss {
		out = append(out, s.Report.Name)
	}
	return out
}

// --- sorting (case 6) ---

// sortReport lays stations across two cascades in an order that does NOT match
// their sort_order, so the handler must re-sort by sort_order.
func sortReport() *model.DailyReport {
	return &model.DailyReport{
		Date: "2026-07-04",
		Cascades: []model.CascadeReport{
			{
				CascadeID: 1,
				Stations: []model.StationReport{
					{OrganizationID: 21, Name: "Mini C (so=30)"},
					{OrganizationID: 31, Name: "Micro C (so=30)"},
				},
			},
			{
				CascadeID: 2,
				Stations: []model.StationReport{
					{OrganizationID: 22, Name: "Mini A (so=10)"},
					{OrganizationID: 32, Name: "Micro A (so=10)"},
					{OrganizationID: 23, Name: "Mini B (so=20)"},
					{OrganizationID: 33, Name: "Micro B (so=20)"},
				},
			},
		},
	}
}

func TestExportMiniMicro_SortsBySortOrder(t *testing.T) {
	types := map[int64][]string{
		21: {"mini"}, 22: {"mini"}, 23: {"mini"},
		31: {"micro"}, 32: {"micro"}, 33: {"micro"},
	}
	configs := mmConfigs(map[int64]int{
		21: 30, 22: 10, 23: 20,
		31: 30, 32: 10, 33: 20,
	})
	gen := &minimicroGenFunc{}
	h := setupMiniMicroRouter(t,
		&mockReportBuilder{report: sortReport()},
		&mockPlanGetter{plans: nil},
		&mockOrgTypesGetter{types: types},
		&mockGESConfigGetter{configs: configs},
		gen,
	)
	rr := doMiniMicroGET(t, h, "date=2026-07-04")
	if rr.Code != http.StatusOK {
		t.Fatalf("status: got %d, want 200. body=%s", rr.Code, rr.Body.String())
	}
	p := gen.captured
	if p == nil {
		t.Fatal("generator not called")
	}

	wantMini := []int64{22, 23, 21} // so 10, 20, 30
	gotMini := mmOrgs(p.Mini)
	if !int64SliceEq(gotMini, wantMini) {
		t.Errorf("Mini order: got %v, want %v", gotMini, wantMini)
	}
	wantMicro := []int64{32, 33, 31}
	gotMicro := mmOrgs(p.Micro)
	if !int64SliceEq(gotMicro, wantMicro) {
		t.Errorf("Micro order: got %v, want %v", gotMicro, wantMicro)
	}
}

func mmOrgs(ss []minimicro.Station) []int64 {
	out := make([]int64, 0, len(ss))
	for _, s := range ss {
		out = append(out, s.Report.OrganizationID)
	}
	return out
}

func int64SliceEq(a, b []int64) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// --- YTD plan wiring (case 7) ---

func TestExportMiniMicro_YTDPlanWiring(t *testing.T) {
	// Station 20 (mini) has 10.0 per month; date is July (month 7) so YTD =
	// months 1..7 = 70.0. Months 8..12 excluded.
	plans := make([]model.PlanRow, 0, 12)
	for m := 1; m <= 12; m++ {
		plans = append(plans, model.PlanRow{OrganizationID: 20, Year: 2026, Month: m, PlanMlnKWh: 10.0})
	}
	report := &model.DailyReport{
		Date: "2026-07-04",
		Cascades: []model.CascadeReport{{
			CascadeID: 1,
			Stations: []model.StationReport{
				{OrganizationID: 20, Name: "Mini station"},
			},
		}},
	}
	gen := &minimicroGenFunc{}
	h := setupMiniMicroRouter(t,
		&mockReportBuilder{report: report},
		&mockPlanGetter{plans: plans},
		&mockOrgTypesGetter{types: map[int64][]string{20: {"mini"}}},
		&mockGESConfigGetter{configs: mmConfigs(map[int64]int{20: 0})},
		gen,
	)
	rr := doMiniMicroGET(t, h, "date=2026-07-04")
	if rr.Code != http.StatusOK {
		t.Fatalf("status: got %d, want 200. body=%s", rr.Code, rr.Body.String())
	}
	p := gen.captured
	if p == nil || len(p.Mini) != 1 {
		t.Fatalf("expected 1 mini station, captured=%+v", p)
	}
	if got := p.Mini[0].YTDPlan; got != 70.0 {
		t.Errorf("YTDPlan: got %v, want 70.0", got)
	}
}

// --- happy path (case 8) ---

func TestExportMiniMicro_Success(t *testing.T) {
	gen := &minimicroGenFunc{}
	h := setupMiniMicroRouter(t,
		&mockReportBuilder{report: classifyReport()},
		&mockPlanGetter{plans: testPlans()},
		&mockOrgTypesGetter{types: classifyTypes()},
		&mockGESConfigGetter{configs: mmConfigs(map[int64]int{10: 0, 20: 0, 30: 0, 40: 1})},
		gen,
	)
	rr := doMiniMicroGET(t, h, "date=2026-07-04&format=excel")
	if rr.Code != http.StatusOK {
		t.Fatalf("status: got %d, want 200. body=%s", rr.Code, rr.Body.String())
	}
	ct := rr.Header().Get("Content-Type")
	wantCT := "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
	if ct != wantCT {
		t.Errorf("Content-Type: got %q, want %q", ct, wantCT)
	}
	cd := rr.Header().Get("Content-Disposition")
	if !contains(cd, "GES-mini-micro-2026-07-04.xlsx") {
		t.Errorf("Content-Disposition: got %q, want to contain %q", cd, "GES-mini-micro-2026-07-04.xlsx")
	}
	if rr.Body.Len() == 0 {
		t.Error("response body is empty")
	}
	p := gen.captured
	if p == nil {
		t.Fatal("generator not called")
	}
	wantDate, _ := time.Parse("2006-01-02", "2026-07-04")
	if !p.Date.Equal(wantDate) {
		t.Errorf("captured Date: got %v, want %v", p.Date, wantDate)
	}
}

func contains(s, sub string) bool {
	return len(s) >= len(sub) && (indexOf(s, sub) >= 0)
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}
