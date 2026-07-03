package shutdowns

import (
	"context"
	"errors"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/go-chi/render"
	"github.com/go-playground/validator/v10"
	"log/slog"
	"net/http"
	resp "srmt-admin/internal/lib/api/response"
	"srmt-admin/internal/lib/dto"
	"srmt-admin/internal/lib/logger/sl"
	"srmt-admin/internal/lib/service/auth"
	"srmt-admin/internal/lib/service/dayrotation/cutoffs"
	"srmt-admin/internal/storage"
	"time"
)

type addRequest struct {
	OrganizationID      int64      `json:"organization_id" validate:"required"`
	StartTime           time.Time  `json:"start_time" validate:"required"`
	EndTime             *time.Time `json:"end_time,omitempty"`
	Reason              *string    `json:"reason,omitempty"`
	GenerationLossKwh   *float64   `json:"generation_loss_kwh,omitempty"`
	ReportedByContactID *int64     `json:"reported_by_contact_id,omitempty"`

	IdleDischargeVolume *float64 `json:"idle_discharge_volume,omitempty"`
	Force               bool     `json:"force,omitempty"`
	FileIDs             []int64  `json:"file_ids,omitempty"`
}

type addResponse struct {
	resp.Response
	ID int64 `json:"id"`
}

type ShutdownAdder interface {
	AddShutdown(ctx context.Context, req dto.AddShutdownRequest, loc *time.Location) (int64, error)
	LinkShutdownFiles(ctx context.Context, shutdownID int64, fileIDs []int64) error
	GetOrganizationParentID(ctx context.Context, orgID int64) (*int64, error)
}

func Add(log *slog.Logger, adder ShutdownAdder, loc *time.Location) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		const op = "handlers.shutdown.Add"
		log := log.With(slog.String("op", op), slog.String("request_id", middleware.GetReqID(r.Context())))

		userID, err := auth.GetUserID(r.Context())
		if err != nil {
			log.Error("failed to get user id from context", sl.Err(err))
			render.Status(r, http.StatusUnauthorized)
			render.JSON(w, r, resp.Unauthorized("Not authenticated"))
			return
		}

		var req addRequest
		if err := render.DecodeJSON(r.Body, &req); err != nil {
			log.Error("failed to decode request", sl.Err(err))
			render.Status(r, http.StatusBadRequest)
			render.JSON(w, r, resp.BadRequest("Invalid request format"))
			return
		}

		// Validate request
		if err := validator.New().Struct(req); err != nil {
			var vErrs validator.ValidationErrors
			errors.As(err, &vErrs)
			log.Error("validation failed", sl.Err(err))
			render.Status(r, http.StatusBadRequest)
			render.JSON(w, r, resp.ValidationErrors(vErrs))
			return
		}

		if req.IdleDischargeVolume != nil && req.EndTime == nil {
			log.Warn("validation failed: end_time is required if idle_discharge_volume is provided")
			render.Status(r, http.StatusBadRequest)
			render.JSON(w, r, resp.BadRequest("end_time is required when providing idle_discharge_volume"))
			return
		}
		if req.EndTime != nil && !req.EndTime.After(req.StartTime) {
			log.Warn("validation failed: end_time must be after start_time")
			render.Status(r, http.StatusBadRequest)
			render.JSON(w, r, resp.BadRequest("end_time must be after start_time"))
			return
		}

		if err := auth.CheckCascadeStationAccess(r.Context(), req.OrganizationID, adder); err != nil {
			if errors.Is(err, auth.ErrForbidden) || errors.Is(err, auth.ErrNoOrganization) {
				log.Warn("cascade access denied", slog.Int64("user_id", userID), slog.Int64("target_org_id", req.OrganizationID))
				render.Status(r, http.StatusForbidden)
				render.JSON(w, r, resp.Forbidden("Нет доступа к организации"))
				return
			}
			log.Error("cascade access check failed", sl.Err(err))
			render.Status(r, http.StatusInternalServerError)
			render.JSON(w, r, resp.InternalServerError("Failed to verify organization access"))
			return
		}

		storageReq := dto.AddShutdownRequest{
			OrganizationID:      req.OrganizationID,
			StartTime:           req.StartTime,
			EndTime:             req.EndTime,
			Reason:              req.Reason,
			GenerationLossKwh:   req.GenerationLossKwh,
			ReportedByContactID: req.ReportedByContactID,
			CreatedByUserID:     userID,

			IdleDischargeVolumeThousandM3: req.IdleDischargeVolume,
			Force:                         req.Force,
			FileIDs:                       req.FileIDs,
		}

		id, err := adder.AddShutdown(r.Context(), storageReq, loc)
		if err != nil {
			if errors.Is(err, storage.ErrOngoingDischargeExists) || errors.Is(err, storage.ErrDuplicate) {
				log.Warn("ongoing discharge exists", "org_id", req.OrganizationID)
				render.Status(r, http.StatusConflict)
				render.JSON(w, r, resp.Conflict("Для данной организации уже существует незавершенный холостой сброс"))
				return
			}
			if errors.Is(err, storage.ErrCheckConstraintViolation) {
				log.Warn("new start time is before existing discharge start time", "org_id", req.OrganizationID)
				render.Status(r, http.StatusBadRequest)
				render.JSON(w, r, resp.BadRequest("Время начала остановки раньше начала текущего незавершённого холостого сброса"))
				return
			}
			if errors.Is(err, storage.ErrForeignKeyViolation) {
				log.Warn("FK violation (org or contact not found)")
				render.Status(r, http.StatusBadRequest)
				render.JSON(w, r, resp.BadRequest("Invalid organization_id or reported_by_contact_id"))
				return
			}
			if errors.Is(err, cutoffs.ErrBackdateTooOld) {
				log.Warn("start_time too far in the past", "start_time", req.StartTime)
				render.Status(r, http.StatusBadRequest)
				render.JSON(w, r, resp.BadRequest("start_time is more than 90 days in the past"))
				return
			}
			log.Error("failed to add shutdown", sl.Err(err))
			render.Status(r, http.StatusInternalServerError)
			render.JSON(w, r, resp.InternalServerError("Failed to add shutdown"))
			return
		}

		// Link files if provided
		if len(req.FileIDs) > 0 {
			if err := adder.LinkShutdownFiles(r.Context(), id, req.FileIDs); err != nil {
				log.Error("failed to link files", sl.Err(err))
				// Don't fail the request, just log the error
			}
		}

		log.Info("shutdown added successfully",
			slog.Int64("id", id),
			slog.Int64("user_id", userID),
			slog.Int64("target_org_id", req.OrganizationID),
			slog.Int("files", len(req.FileIDs)),
		)

		render.Status(r, http.StatusCreated)
		render.JSON(w, r, addResponse{
			Response: resp.Created(),
			ID:       id,
		})
	}
}
