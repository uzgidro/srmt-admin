package shutdown

import (
	"srmt-admin/internal/lib/dto"
	"srmt-admin/internal/lib/model/file"
	"srmt-admin/internal/lib/model/user"
	"time"
)

type ResponseModel struct {
	ID                int64           `json:"id"`
	OrganizationID    int64           `json:"organization_id"`
	OrganizationName  string          `json:"organization_name"`
	StartedAt         time.Time       `json:"started_at"`
	EndedAt           *time.Time      `json:"ended_at,omitempty"`
	Reason            *string         `json:"reason,omitempty"`
	CreatedByUser     *user.ShortInfo `json:"created_by"`
	GenerationLossKwh *float64        `json:"generation_loss_kwh,omitempty"`
	CreatedAt         time.Time       `json:"created_at"`
	Viewed            bool            `json:"viewed"`

	IdleDischargeVolumeThousandM3 *float64     `json:"idle_discharge_volume,omitempty"`
	Files                         []file.Model `json:"files,omitempty"`
}

// ResponseWithURLs is the API response model with presigned file URLs
type ResponseWithURLs struct {
	ID                int64           `json:"id"`
	OrganizationID    int64           `json:"organization_id"`
	OrganizationName  string          `json:"organization_name"`
	StartedAt         time.Time       `json:"started_at"`
	EndedAt           *time.Time      `json:"ended_at,omitempty"`
	Reason            *string         `json:"reason,omitempty"`
	CreatedByUser     *user.ShortInfo `json:"created_by"`
	GenerationLossKwh *float64        `json:"generation_loss_kwh,omitempty"`
	CreatedAt         time.Time       `json:"created_at"`
	Viewed            bool            `json:"viewed"`

	IdleDischargeVolumeThousandM3 *float64           `json:"idle_discharge_volume,omitempty"`
	Files                         []dto.FileResponse `json:"files,omitempty"`
}

type GroupedResponse struct {
	Ges   []*ResponseModel `json:"ges"`
	Mini  []*ResponseModel `json:"mini"`
	Micro []*ResponseModel `json:"micro"`
	Other []*ResponseModel `json:"other,omitempty"`
}

// GroupedResponseWithURLs is the API response model with presigned file URLs for grouped shutdowns
type GroupedResponseWithURLs struct {
	Ges   []*ResponseWithURLs `json:"ges"`
	Mini  []*ResponseWithURLs `json:"mini"`
	Micro []*ResponseWithURLs `json:"micro"`
	Other []*ResponseWithURLs `json:"other,omitempty"`
}
