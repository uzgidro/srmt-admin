package summary

import (
	"math"
	"time"

	"srmt-admin/internal/lib/model/discharge"
)

// axisBucket is one slot of the granularity axis: the formatted period label
// plus the bucket duration in seconds, clipped to the requested period.
type axisBucket struct {
	label   string
	seconds float64
}

// metricAcc accumulates raw (unrounded) volume and generation loss per axis
// index for one aggregation node (HPP, cascade or grand total).
type metricAcc struct {
	vol  []float64
	loss []float64
}

func newMetricAcc(n int) metricAcc {
	return metricAcc{vol: make([]float64, n), loss: make([]float64, n)}
}

// buildSummary assembles the cascade→HPP hierarchy and all totals from the
// flat dense (station × bucket) grid returned by the repository.
//
// The SQL orders rows by cascade_sort → hpp_sort → bucket, and the grouping
// below keys on CascadeID/HPPID changes (current-pointer switching, same
// pattern as GetAllDischarges in internal/storage/repo/discharge.go). The
// bucket axis itself is regenerated in Go from the period boundaries, so a
// row is never silently dropped even if it arrives out of axis order.
//
// Totals policy: Volume/Loss are plain sums of raw (unrounded) values;
// AvgFlowRateM3S = Σvolume*1e6 / Σbucket_seconds — never an average of
// averages. Rounding to 3 decimals happens here, on final assembly only.
func buildSummary(rows []discharge.SummaryRow, from, to, granularity string, loc *time.Location, fromT, toExclusive time.Time) discharge.Summary {
	axis := bucketAxis(fromT, toExclusive, granularity, loc)
	index := make(map[string]int, len(axis))
	for i, b := range axis {
		index[b.label] = i
	}

	// Pre-pass: SQL is authoritative on clipped bucket durations (they feed
	// the avg denominators), and any label outside the Go-computed axis is
	// appended defensively instead of being dropped.
	for i := range rows {
		label := formatPeriod(rows[i].BucketStart, granularity)
		if j, ok := index[label]; ok {
			if rows[i].BucketSeconds > 0 {
				axis[j].seconds = rows[i].BucketSeconds
			}
			continue
		}
		axis = append(axis, axisBucket{label: label, seconds: rows[i].BucketSeconds})
		index[label] = len(axis) - 1
	}

	type hppNode struct {
		id   int64
		name string
		acc  metricAcc
	}
	type cascadeNode struct {
		id   int64
		name string
		acc  metricAcc
		hpps []*hppNode
	}

	grand := newMetricAcc(len(axis))
	var cascades []*cascadeNode
	var curCas *cascadeNode
	var curHPP *hppNode

	for _, row := range rows {
		cid, cname := int64(0), "" // NULL cascade → pseudo-cascade {0, ""}
		if row.CascadeID != nil {
			cid = *row.CascadeID
		}
		if row.CascadeName != nil {
			cname = *row.CascadeName
		}

		if curCas == nil || curCas.id != cid {
			curCas = &cascadeNode{id: cid, name: cname, acc: newMetricAcc(len(axis))}
			cascades = append(cascades, curCas)
			curHPP = nil
		}
		if curHPP == nil || curHPP.id != row.HPPID {
			curHPP = &hppNode{id: row.HPPID, name: row.HPPName, acc: newMetricAcc(len(axis))}
			curCas.hpps = append(curCas.hpps, curHPP)
		}

		i := index[formatPeriod(row.BucketStart, granularity)]
		curHPP.acc.vol[i] += row.VolumeMlnM3
		curHPP.acc.loss[i] += row.GenerationLossMWh
		curCas.acc.vol[i] += row.VolumeMlnM3
		curCas.acc.loss[i] += row.GenerationLossMWh
		grand.vol[i] += row.VolumeMlnM3
		grand.loss[i] += row.GenerationLossMWh
	}

	var totalSeconds float64
	for _, b := range axis {
		totalSeconds += b.seconds
	}

	// finalize renders one aggregation node: rounded per-bucket metrics over
	// the full axis plus the duration-weighted total.
	finalize := func(acc metricAcc) ([]discharge.SummaryBucket, discharge.SummaryMetrics) {
		buckets := make([]discharge.SummaryBucket, len(axis))
		var sumVol, sumLoss float64
		for i, ab := range axis {
			buckets[i] = discharge.SummaryBucket{
				Period: ab.label,
				SummaryMetrics: discharge.SummaryMetrics{
					VolumeMlnM3:       round3(acc.vol[i]),
					AvgFlowRateM3S:    round3(avgFlow(acc.vol[i], ab.seconds)),
					GenerationLossMWh: round3(acc.loss[i]),
				},
			}
			sumVol += acc.vol[i]
			sumLoss += acc.loss[i]
		}
		total := discharge.SummaryMetrics{
			VolumeMlnM3:       round3(sumVol),
			AvgFlowRateM3S:    round3(avgFlow(sumVol, totalSeconds)),
			GenerationLossMWh: round3(sumLoss),
		}
		return buckets, total
	}

	out := discharge.Summary{
		From:        from,
		To:          to,
		Granularity: granularity,
		Cascades:    make([]discharge.CascadeSummary, 0, len(cascades)),
	}
	for _, c := range cascades {
		cs := discharge.CascadeSummary{
			ID:   c.id,
			Name: c.name,
			HPPs: make([]discharge.HPPSummary, 0, len(c.hpps)),
		}
		cs.Buckets, cs.Total = finalize(c.acc)
		for _, h := range c.hpps {
			hs := discharge.HPPSummary{ID: h.id, Name: h.name}
			hs.Buckets, hs.Total = finalize(h.acc)
			cs.HPPs = append(cs.HPPs, hs)
		}
		out.Cascades = append(out.Cascades, cs)
	}
	out.GrandTotal.Buckets, out.GrandTotal.Total = finalize(grand)

	return out
}

// bucketAxis generates the full granularity axis covering [fromT, toExclusive).
// The first and last buckets are clipped to the period, but keep the label of
// the whole calendar bucket (e.g. from=2026-01-15, granularity=month → label
// "2026-01" with only 17 days of seconds).
//
// Boundaries are CALENDAR midnights in loc (00:00), NOT the operational-day
// 05:00 cutoff used by the daily discharge reports. This is an explicit,
// user-confirmed product decision (see docs/discharge-summary-api.md) — do
// not "fix" it to 05:00.
func bucketAxis(fromT, toExclusive time.Time, granularity string, loc *time.Location) []axisBucket {
	truncate := func(t time.Time) time.Time {
		switch granularity {
		case "day":
			return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, loc)
		case "year":
			return time.Date(t.Year(), 1, 1, 0, 0, 0, 0, loc)
		default: // month
			return time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, loc)
		}
	}
	step := func(t time.Time) time.Time {
		switch granularity {
		case "day":
			return t.AddDate(0, 0, 1)
		case "year":
			return t.AddDate(1, 0, 0)
		default: // month
			return t.AddDate(0, 1, 0)
		}
	}

	var axis []axisBucket
	for cur := truncate(fromT); cur.Before(toExclusive); cur = step(cur) {
		start, end := cur, step(cur)
		if start.Before(fromT) {
			start = fromT
		}
		if end.After(toExclusive) {
			end = toExclusive
		}
		axis = append(axis, axisBucket{
			label:   formatPeriod(cur, granularity),
			seconds: end.Sub(start).Seconds(),
		})
	}
	return axis
}

// formatPeriod renders a bucket label from its start timestamp. The
// timestamp comes from SQL already in local wall time — format it as-is,
// never convert with .In(loc).
func formatPeriod(t time.Time, granularity string) string {
	switch granularity {
	case "day":
		return t.Format("2006-01-02")
	case "year":
		return t.Format("2006")
	default: // month
		return t.Format("2006-01")
	}
}

// avgFlow converts a volume in mln m³ spread over a duration into m³/s.
// Zero-length buckets (impossible for a well-formed period, but defensive)
// yield 0 instead of ±Inf/NaN.
func avgFlow(volumeMlnM3, seconds float64) float64 {
	if seconds <= 0 {
		return 0
	}
	return volumeMlnM3 * 1e6 / seconds
}

// round3 rounds to 3 decimal places; applied once, on final assembly.
func round3(v float64) float64 {
	return math.Round(v*1000) / 1000
}
