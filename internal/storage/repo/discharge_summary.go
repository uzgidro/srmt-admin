package repo

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"srmt-admin/internal/lib/model/discharge"
)

// summaryGranularities is the whitelist of bucket granularities accepted by
// GetDischargeSummary. Checked in Go BEFORE any db access; the value is then
// passed to SQL only as a bind parameter ($4) for date_trunc / interval —
// never interpolated into the query text.
var summaryGranularities = map[string]struct{}{
	"day":   {},
	"month": {},
	"year":  {},
}

// GetDischargeSummary returns the dense (station × bucket) grid of idle
// water discharge losses for [from, toExclusive), bucketed by granularity
// in local calendar time (tz). Every station in ges_config gets a row for
// every bucket, zeros included; stations outside the registry that have
// discharges in the period are appended as a safety net. Discharges are
// split proportionally across the buckets they overlap; generation loss
// (shutdowns.generation_loss_mwh, 1:1 link) is split by the same
// overlap/total-duration ratio. Ongoing discharges (end_time NULL) count up
// to min(NOW(), period end).
//
// from and toExclusive must be calendar midnights in tz. Rows come back
// ordered cascade → HPP → bucket, ready for single-pass assembly.
func (r *Repo) GetDischargeSummary(
	ctx context.Context,
	from, toExclusive time.Time,
	granularity string,
	tz *time.Location,
) ([]discharge.SummaryRow, error) {
	const op = "storage.repo.GetDischargeSummary"

	if _, ok := summaryGranularities[granularity]; !ok {
		return nil, fmt.Errorf("%s: unsupported granularity %q (expected day, month or year)", op, granularity)
	}

	rows, err := r.db.QueryContext(ctx, dischargeSummaryQuery(),
		from, toExclusive, tz.String(), granularity,
	)
	if err != nil {
		return nil, fmt.Errorf("%s: query: %w", op, err)
	}
	defer rows.Close()

	result := make([]discharge.SummaryRow, 0)
	for rows.Next() {
		var row discharge.SummaryRow
		var cascadeID sql.NullInt64
		var cascadeName sql.NullString

		// bucket_start is a plain timestamp (local wall-clock time) — scan it
		// as-is; callers format it without any .In(loc) conversion.
		if err := rows.Scan(
			&cascadeID,
			&cascadeName,
			&row.HPPID,
			&row.HPPName,
			&row.BucketStart,
			&row.BucketSeconds,
			&row.VolumeMlnM3,
			&row.GenerationLossMWh,
		); err != nil {
			return nil, fmt.Errorf("%s: scan: %w", op, err)
		}

		if cascadeID.Valid {
			row.CascadeID = &cascadeID.Int64
		}
		if cascadeName.Valid {
			row.CascadeName = &cascadeName.String
		}

		result = append(result, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("%s: rows: %w", op, err)
	}

	return result, nil
}

// dischargeSummaryQuery returns the SQL for the discharge summary grid.
// Function form so structural tests can pin its invariants — see
// discharge_summary_test.go.
//
// Parameters:
//
//	$1 timestamptz — period start (from 00:00 local, inclusive)
//	$2 timestamptz — period end   ((to+1d) 00:00 local, exclusive)
//	$3 text        — IANA timezone name (bucket boundaries are calendar
//	                 midnights in this zone)
//	$4 text        — granularity: day | month | year (whitelisted in Go)
//
// Bucketing happens in local time: timestamptz → AT TIME ZONE → date_trunc/
// generate_series over local timestamps → back to timestamptz for the
// overlap math. Asia/Tashkent has no DST, so the round-trip is safe.
// bucket_label stays a local timestamp and is returned as-is.
//
// NOW() is evaluated once per statement, so all ongoing-discharge clips see
// a single consistent snapshot.
func dischargeSummaryQuery() string {
	return `
WITH params AS (
    SELECT $1::timestamptz AS period_start,   -- from 00:00 local (incl)
           $2::timestamptz AS period_end,     -- (to+1d) 00:00 (excl)
           $3::text AS tz, $4::text AS gran
),
buckets AS (
    SELECT gs AS bucket_label,
           GREATEST(gs, p.period_start AT TIME ZONE p.tz) AT TIME ZONE p.tz AS bucket_start,
           LEAST(gs + ('1 ' || p.gran)::interval,
                 p.period_end AT TIME ZONE p.tz) AT TIME ZONE p.tz AS bucket_end
    FROM params p,
    LATERAL generate_series(
        date_trunc(p.gran, p.period_start AT TIME ZONE p.tz),
        (p.period_end AT TIME ZONE p.tz) - interval '1 microsecond',
        ('1 ' || p.gran)::interval) AS gs
),
stations AS (
    SELECT gc.organization_id AS hpp_id, o.name AS hpp_name,
           gc.sort_order AS hpp_sort,
           o.parent_organization_id AS cascade_id, po.name AS cascade_name,
           COALESCE(cc.sort_order, 2147483647) AS cascade_sort
    FROM ges_config gc
    JOIN organizations o ON o.id = gc.organization_id
    LEFT JOIN organizations po ON po.id = o.parent_organization_id
    LEFT JOIN cascade_config cc ON cc.organization_id = po.id
    UNION
    -- страховка: станции вне ges_config со сбросами в периоде
    SELECT o.id, o.name, 2147483647, o.parent_organization_id, po.name,
           COALESCE(cc.sort_order, 2147483647)
    FROM organizations o
    LEFT JOIN organizations po ON po.id = o.parent_organization_id
    LEFT JOIN cascade_config cc ON cc.organization_id = po.id
    WHERE o.id IN (SELECT DISTINCT d.organization_id
                   FROM idle_water_discharges d, params p
                   WHERE d.start_time < p.period_end
                     AND COALESCE(d.end_time, NOW()) > p.period_start)
      AND o.id NOT IN (SELECT organization_id FROM ges_config)
),
-- Имя CTE bucket_overlaps, а не overlaps: OVERLAPS — зарезервированный
-- SQL-оператор (a,b) OVERLAPS (c,d), голое overlaps как имя CTE даёт
-- syntax error 42601.
bucket_overlaps AS (
    -- GREATEST(0, ...): у future-dated ongoing сброса (start_time > NOW(),
    -- end_time NULL — возможно через backdate-ручку) месячный/годовой бакет,
    -- покрывающий и NOW() и start_time, проходит join-условие, но
    -- LEAST(NOW(), bucket_end) - GREATEST(start_time, bucket_start)
    -- отрицателен → без клампа объём уходил бы в минус.
    SELECT d.organization_id, b.bucket_label,
           GREATEST(0, EXTRACT(EPOCH FROM (
               LEAST(COALESCE(d.end_time, NOW()), b.bucket_end)
             - GREATEST(d.start_time, b.bucket_start)))) AS overlap_seconds,
           d.flow_rate_m3_s,
           EXTRACT(EPOCH FROM (COALESCE(d.end_time, NOW()) - d.start_time)) AS discharge_seconds,
           sh.generation_loss_mwh
    FROM idle_water_discharges d
    LEFT JOIN shutdowns sh ON sh.idle_discharge_id = d.id
    JOIN buckets b ON d.start_time < b.bucket_end
                  AND COALESCE(d.end_time, NOW()) > b.bucket_start
)
SELECT s.cascade_id, s.cascade_name, s.hpp_id, s.hpp_name,
       b.bucket_label AS bucket_start,
       EXTRACT(EPOCH FROM (b.bucket_end - b.bucket_start)) AS bucket_seconds,
       COALESCE(SUM(o.overlap_seconds * o.flow_rate_m3_s / 1000000.0), 0) AS volume_mln_m3,
       COALESCE(SUM(CASE WHEN o.discharge_seconds > 0
                         THEN o.overlap_seconds / o.discharge_seconds
                              * COALESCE(o.generation_loss_mwh, 0)
                         ELSE 0 END), 0) AS generation_loss_mwh
FROM stations s
CROSS JOIN buckets b
LEFT JOIN bucket_overlaps o ON o.organization_id = s.hpp_id
                    AND o.bucket_label = b.bucket_label
GROUP BY s.cascade_id, s.cascade_name, s.cascade_sort,
         s.hpp_id, s.hpp_name, s.hpp_sort,
         b.bucket_label, b.bucket_start, b.bucket_end
ORDER BY s.cascade_sort, s.cascade_name NULLS LAST, s.hpp_sort, s.hpp_name, b.bucket_label`
}
