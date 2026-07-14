package providers

import (
	"log/slog"
	"net/http"
	"srmt-admin/internal/config"
	"srmt-admin/internal/http-server/middleware/cors"
	"srmt-admin/internal/http-server/middleware/logger"
	"srmt-admin/internal/http-server/router"
	"srmt-admin/internal/lib/service/alarm"
	"srmt-admin/internal/lib/service/dayrotation"
	dischargesvc "srmt-admin/internal/lib/service/discharge"
	dutyviolationssvc "srmt-admin/internal/lib/service/dutyviolations"
	gesreportsvc "srmt-admin/internal/lib/service/ges-report"
	hrmaccess "srmt-admin/internal/lib/service/hrm/access"
	hrmanalytics "srmt-admin/internal/lib/service/hrm/analytics"
	hrmcompetency "srmt-admin/internal/lib/service/hrm/competency"
	hrmdashboard "srmt-admin/internal/lib/service/hrm/dashboard"
	hrmdocument "srmt-admin/internal/lib/service/hrm/document"
	hrmorgstructure "srmt-admin/internal/lib/service/hrm/orgstructure"
	hrmperformance "srmt-admin/internal/lib/service/hrm/performance"
	hrmpersonnel "srmt-admin/internal/lib/service/hrm/personnel"
	hrmrecruiting "srmt-admin/internal/lib/service/hrm/recruiting"
	hrmsalary "srmt-admin/internal/lib/service/hrm/salary"
	hrmtimesheet "srmt-admin/internal/lib/service/hrm/timesheet"
	hrmtraining "srmt-admin/internal/lib/service/hrm/training"
	hrmvacation "srmt-admin/internal/lib/service/hrm/vacation"
	"srmt-admin/internal/lib/service/metrics"
	"srmt-admin/internal/lib/service/reservoir"
	reservoirhourly "srmt-admin/internal/lib/service/reservoir-hourly"
	"srmt-admin/internal/lib/service/reservoirautofill"
	selsvc "srmt-admin/internal/lib/service/sel"
	"srmt-admin/internal/storage/minio"
	mngRepo "srmt-admin/internal/storage/mongo"
	redisRepo "srmt-admin/internal/storage/redis"
	pgRepo "srmt-admin/internal/storage/repo"
	"srmt-admin/internal/token"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/google/wire"
)

// HTTPProviderSet provides HTTP server dependencies
var HTTPProviderSet = wire.NewSet(
	ProvideRouter,
	ProvideHTTPServer,
	ProvideAppContainer,
)

// AppContainer holds all application dependencies
// This replaces the 9 parameters in SetupRoutes
type AppContainer struct {
	Router                   *chi.Mux
	Server                   *http.Server
	Logger                   *slog.Logger
	Config                   *config.Config
	PgRepo                   *pgRepo.Repo
	MongoRepo                *mngRepo.Repo
	MinioRepo                *minio.Repo
	RedisRepo                *redisRepo.Repo
	Token                    *token.Token
	Location                 *time.Location
	MetricsBlender           *metrics.MetricsBlender
	ReservoirFetcher         *reservoir.Fetcher
	HTTPClient               *http.Client
	AlarmProcessor           *alarm.Processor
	HRMPersonnelService      *hrmpersonnel.Service
	HRMVacationService       *hrmvacation.Service
	HRMDashboardService      *hrmdashboard.Service
	HRMTimesheetService      *hrmtimesheet.Service
	HRMSalaryService         *hrmsalary.Service
	HRMRecruitingService     *hrmrecruiting.Service
	HRMTrainingService       *hrmtraining.Service
	HRMDocumentService       *hrmdocument.Service
	HRMAccessService         *hrmaccess.Service
	HRMOrgStructureService   *hrmorgstructure.Service
	HRMCompetencyService     *hrmcompetency.Service
	HRMPerformanceService    *hrmperformance.Service
	HRMAnalyticsService      *hrmanalytics.Service
	ReservoirHourlyService   *reservoirhourly.Service
	DayRotationService       *dayrotation.Service
	ReservoirAutofillService *reservoirautofill.Service
	GESReportService         *gesreportsvc.Service
	DischargeService         *dischargesvc.Service
	DutyViolationsService    *dutyviolationssvc.Service
	SelService               *selsvc.Service
}

// ProvideAppContainer creates the application container
func ProvideAppContainer(
	r *chi.Mux,
	srv *http.Server,
	log *slog.Logger,
	cfg *config.Config,
	pg *pgRepo.Repo,
	mng *mngRepo.Repo,
	minioRepo *minio.Repo,
	redis *redisRepo.Repo,
	tkn *token.Token,
	loc *time.Location,
	metricsBlender *metrics.MetricsBlender,
	reservoirFetcher *reservoir.Fetcher,
	httpClient *http.Client,
	alarmProcessor *alarm.Processor,
	hrmPersonnelSvc *hrmpersonnel.Service,
	hrmVacationSvc *hrmvacation.Service,
	hrmDashboardSvc *hrmdashboard.Service,
	hrmTimesheetSvc *hrmtimesheet.Service,
	hrmSalarySvc *hrmsalary.Service,
	hrmRecruitingSvc *hrmrecruiting.Service,
	hrmTrainingSvc *hrmtraining.Service,
	hrmDocumentSvc *hrmdocument.Service,
	hrmAccessSvc *hrmaccess.Service,
	hrmOrgStructureSvc *hrmorgstructure.Service,
	hrmCompetencySvc *hrmcompetency.Service,
	hrmPerformanceSvc *hrmperformance.Service,
	hrmAnalyticsSvc *hrmanalytics.Service,
	reservoirHourlySvc *reservoirhourly.Service,
	dayRotationSvc *dayrotation.Service,
	reservoirAutofillSvc *reservoirautofill.Service,
	gesReportSvc *gesreportsvc.Service,
	dischargeSvc *dischargesvc.Service,
	dutyViolationsSvc *dutyviolationssvc.Service,
	selSvc *selsvc.Service,
) *AppContainer {
	return &AppContainer{
		Router:                   r,
		Server:                   srv,
		Logger:                   log,
		Config:                   cfg,
		PgRepo:                   pg,
		MongoRepo:                mng,
		MinioRepo:                minioRepo,
		RedisRepo:                redis,
		Token:                    tkn,
		Location:                 loc,
		MetricsBlender:           metricsBlender,
		ReservoirFetcher:         reservoirFetcher,
		HTTPClient:               httpClient,
		AlarmProcessor:           alarmProcessor,
		HRMPersonnelService:      hrmPersonnelSvc,
		HRMVacationService:       hrmVacationSvc,
		HRMDashboardService:      hrmDashboardSvc,
		HRMTimesheetService:      hrmTimesheetSvc,
		HRMSalaryService:         hrmSalarySvc,
		HRMRecruitingService:     hrmRecruitingSvc,
		HRMTrainingService:       hrmTrainingSvc,
		HRMDocumentService:       hrmDocumentSvc,
		HRMAccessService:         hrmAccessSvc,
		HRMOrgStructureService:   hrmOrgStructureSvc,
		HRMCompetencyService:     hrmCompetencySvc,
		HRMPerformanceService:    hrmPerformanceSvc,
		HRMAnalyticsService:      hrmAnalyticsSvc,
		ReservoirHourlyService:   reservoirHourlySvc,
		DayRotationService:       dayRotationSvc,
		ReservoirAutofillService: reservoirAutofillSvc,
		GESReportService:         gesReportSvc,
		DischargeService:         dischargeSvc,
		DutyViolationsService:    dutyViolationsSvc,
		SelService:               selSvc,
	}
}

// ProvideRouter creates and configures the chi router
func ProvideRouter(
	log *slog.Logger,
	cfg *config.Config,
	tkn *token.Token,
	pg *pgRepo.Repo,
	mng *mngRepo.Repo,
	minioRepo *minio.Repo,
	redis *redisRepo.Repo,
	loc *time.Location,
	metricsBlender *metrics.MetricsBlender,
	reservoirFetcher *reservoir.Fetcher,
	httpClient *http.Client,
	alarmProcessor *alarm.Processor,
	hrmPersonnelSvc *hrmpersonnel.Service,
	hrmVacationSvc *hrmvacation.Service,
	hrmDashboardSvc *hrmdashboard.Service,
	hrmTimesheetSvc *hrmtimesheet.Service,
	hrmSalarySvc *hrmsalary.Service,
	hrmRecruitingSvc *hrmrecruiting.Service,
	hrmTrainingSvc *hrmtraining.Service,
	hrmDocumentSvc *hrmdocument.Service,
	hrmAccessSvc *hrmaccess.Service,
	hrmOrgStructureSvc *hrmorgstructure.Service,
	hrmCompetencySvc *hrmcompetency.Service,
	hrmPerformanceSvc *hrmperformance.Service,
	hrmAnalyticsSvc *hrmanalytics.Service,
	reservoirHourlySvc *reservoirhourly.Service,
	gesReportSvc *gesreportsvc.Service,
	dischargeSvc *dischargesvc.Service,
	dutyViolationsSvc *dutyviolationssvc.Service,
	selSvc *selsvc.Service,
) *chi.Mux {
	r := chi.NewRouter()

	// Middleware stack (moved from main.go)
	r.Use(middleware.RequestID)
	r.Use(middleware.RealIP)
	r.Use(logger.New(log))
	r.Use(middleware.Recoverer)
	r.Use(cors.New(cfg.AllowedOrigins))

	// Setup routes with new container pattern
	deps := &router.AppDependencies{
		Log:                    log,
		Token:                  tkn,
		PgRepo:                 pg,
		MongoRepo:              mng,
		MinioRepo:              minioRepo,
		RedisRepo:              redis,
		Config:                 *cfg,
		Location:               loc,
		MetricsBlender:         metricsBlender,
		ReservoirFetcher:       reservoirFetcher,
		HTTPClient:             httpClient,
		TemplateOverrideDir:    cfg.TemplateOverridePath,
		AlarmProcessor:         alarmProcessor,
		HRMPersonnelService:    hrmPersonnelSvc,
		HRMVacationService:     hrmVacationSvc,
		HRMDashboardService:    hrmDashboardSvc,
		HRMTimesheetService:    hrmTimesheetSvc,
		HRMSalaryService:       hrmSalarySvc,
		HRMRecruitingService:   hrmRecruitingSvc,
		HRMTrainingService:     hrmTrainingSvc,
		HRMDocumentService:     hrmDocumentSvc,
		HRMAccessService:       hrmAccessSvc,
		HRMOrgStructureService: hrmOrgStructureSvc,
		HRMCompetencyService:   hrmCompetencySvc,
		HRMPerformanceService:  hrmPerformanceSvc,
		HRMAnalyticsService:    hrmAnalyticsSvc,
		ReservoirHourlyService: reservoirHourlySvc,
		GESReportService:       gesReportSvc,
		DischargeService:       dischargeSvc,
		DutyViolationsService:  dutyViolationsSvc,
		SelService:             selSvc,
	}

	router.SetupRoutes(r, deps)

	return r
}

// ProvideHTTPServer creates the HTTP server
func ProvideHTTPServer(r *chi.Mux, cfg *config.Config) *http.Server {
	return &http.Server{
		Addr:         cfg.HttpServer.Address,
		Handler:      r,
		ReadTimeout:  cfg.HttpServer.Timeout,
		WriteTimeout: cfg.HttpServer.Timeout,
		IdleTimeout:  cfg.HttpServer.IdleTimeout,
	}
}
