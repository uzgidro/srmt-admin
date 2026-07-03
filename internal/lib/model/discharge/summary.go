package discharge

import "time"

// SummaryRow is one flat (station × bucket) row from the repository's
// discharge-summary query. The grid is dense: every station configured in
// ges_config gets a row for every bucket of the requested period, zeros
// included. Hierarchy (cascade → HPP) and all totals are assembled in Go
// by the handler layer — see handlers/discharge/summary.
type SummaryRow struct {
	CascadeID         *int64  // NULL → станция без каскада (parent_organization_id IS NULL)
	CascadeName       *string
	HPPID             int64
	HPPName           string
	BucketStart       time.Time // календарный старт бакета в local-времени; форматировать без .In(loc)
	BucketSeconds     float64   // длительность бакета, обрезанная границами периода
	VolumeMlnM3       float64
	GenerationLossKwh float64
}

// SummaryMetrics is the metric triple repeated on every aggregation level.
//
// AvgFlowRateM3S is defined as VolumeMlnM3*1e6 / bucket-duration-seconds:
// the loss intensity spread over the whole bucket, NOT over the time the
// discharges were actually open. For totals it is Σvolume*1e6 / Σseconds —
// never an average of averages.
type SummaryMetrics struct {
	VolumeMlnM3       float64 `json:"volume_mln_m3"`
	AvgFlowRateM3S    float64 `json:"avg_flow_rate_m3_s"`
	GenerationLossKwh float64 `json:"generation_loss_kwh"`
}

// SummaryBucket is one granularity bucket on any aggregation level.
// Period format depends on granularity: day → "2026-01-15",
// month → "2026-01", year → "2026".
type SummaryBucket struct {
	Period string `json:"period"`
	SummaryMetrics
}

// HPPSummary is the per-station block: full bucket axis plus a total over
// the whole requested period.
type HPPSummary struct {
	ID      int64           `json:"id"`
	Name    string          `json:"name"`
	Buckets []SummaryBucket `json:"buckets"`
	Total   SummaryMetrics  `json:"total"`
}

// CascadeSummary aggregates the stations that share a parent organization.
// Buckets are the element-wise sum over its HPPs' buckets. ID 0 with an
// empty Name is the pseudo-cascade collecting stations without a parent
// (same convention as ges-report).
type CascadeSummary struct {
	ID      int64           `json:"id"`
	Name    string          `json:"name"`
	Buckets []SummaryBucket `json:"buckets"`
	Total   SummaryMetrics  `json:"total"`
	HPPs    []HPPSummary    `json:"hpps"`
}

// SummaryGrandTotal is the whole-system aggregation: full bucket axis
// (element-wise sum over all cascades) plus one overall total.
type SummaryGrandTotal struct {
	Buckets []SummaryBucket `json:"buckets"`
	Total   SummaryMetrics  `json:"total"`
}

// Summary is the response payload of GET /discharges/summary.
type Summary struct {
	From        string            `json:"from"`
	To          string            `json:"to"`
	Granularity string            `json:"granularity"`
	Cascades    []CascadeSummary  `json:"cascades"`
	GrandTotal  SummaryGrandTotal `json:"grand_total"`
}
