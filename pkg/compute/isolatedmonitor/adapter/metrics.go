package adapter

import (
	"context"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"

	"yunion.io/x/jsonutils"
	"yunion.io/x/pkg/errors"

	monitorapi "yunion.io/x/onecloud/pkg/apis/monitor"
	"yunion.io/x/onecloud/pkg/cloudcommon/consts"
	"yunion.io/x/onecloud/pkg/compute/isolatedmonitor"
	"yunion.io/x/onecloud/pkg/mcclient/auth"
	monitormod "yunion.io/x/onecloud/pkg/mcclient/modules/monitor"
)

const (
	snapshotFrom     = "now-1h"
	snapshotTo       = "now"
	snapshotInterval = "60s"
)

type UsageReader struct{}

func NewUsageReader() *UsageReader {
	return &UsageReader{}
}

type snapshotQuerySpec struct {
	Key         string
	Measurement string
	Field       string
	Tags        []monitorapi.MetricQueryTag
	GroupBy     []string
}

type snapshotQueryResult struct {
	spec   snapshotQuerySpec
	result *monitorapi.MetricsQueryResult
	err    error
}

func (r *UsageReader) ReadCurrentHAMiUsage(
	ctx context.Context,
	device isolatedmonitor.Device,
	guestIDs []string,
) (isolatedmonitor.HAMiUsage, error) {
	usage := isolatedmonitor.HAMiUsage{
		PerGuestMB: map[string]int64{},
	}
	if !strings.EqualFold(device.Vendor, "nvidia") || device.Index < 0 {
		return usage, nil
	}
	usage.PerSliceSupported = true

	specs := buildSnapshotQuerySpecs(device, guestIDs)
	results := runSnapshotQueries(ctx, specs)
	var firstErr error
	for _, item := range results {
		if item.err != nil {
			if firstErr == nil {
				firstErr = item.err
			}
			if item.spec.Key == "slice_memory_used" {
				usage.PerSliceSupported = false
			}
			continue
		}
		switch item.spec.Key {
		case "memory_used":
			usage.UsedMB = latestMB(item.result)
		case "memory_total":
			usage.TotalMB = latestMB(item.result)
		case "slice_memory_used":
			for guestID, value := range latestBySeriesTag(item.result, "id") {
				usage.PerGuestMB[guestID] = value
			}
		}
	}
	return usage, firstErr
}

func buildSnapshotQuerySpecs(device isolatedmonitor.Device, guestIDs []string) []snapshotQuerySpec {
	specs := []snapshotQuerySpec{
		{
			Key:         "memory_used",
			Measurement: "nvidia_smi",
			Field:       "memory_used",
			Tags:        deviceTags(device),
		},
		{
			Key:         "memory_total",
			Measurement: "nvidia_smi",
			Field:       "memory_total",
			Tags:        deviceTags(device),
		},
	}
	ids := make([]string, 0, len(guestIDs))
	for _, id := range guestIDs {
		if id != "" {
			ids = append(ids, id)
		}
	}
	if len(ids) > 0 {
		specs = append(specs, snapshotQuerySpec{
			Key:         "slice_memory_used",
			Measurement: "pod_nvidia_gpu",
			Field:       "mem",
			Tags: []monitorapi.MetricQueryTag{
				{
					Key:      "host_id",
					Operator: "=",
					Value:    device.HostID,
				},
				{
					Key:      "physical_index",
					Operator: "=",
					Value:    strconv.Itoa(device.Index),
				},
				{
					Key:      "id",
					Operator: "=~",
					Value:    podIDRegex(ids),
				},
			},
			GroupBy: []string{"id"},
		})
	}
	return specs
}

func deviceTags(device isolatedmonitor.Device) []monitorapi.MetricQueryTag {
	return []monitorapi.MetricQueryTag{
		{
			Key:      "host_id",
			Operator: "=",
			Value:    device.HostID,
		},
		{
			Key:      "index",
			Operator: "=",
			Value:    strconv.Itoa(device.Index),
		},
	}
}

func podIDRegex(ids []string) string {
	quoted := make([]string, 0, len(ids))
	for _, id := range ids {
		quoted = append(quoted, regexp.QuoteMeta(id))
	}
	sort.Strings(quoted)
	return "/^(" + strings.Join(quoted, "|") + ")$/"
}

func runSnapshotQueries(ctx context.Context, specs []snapshotQuerySpec) []snapshotQueryResult {
	results := make([]snapshotQueryResult, len(specs))
	var wg sync.WaitGroup
	for i := range specs {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			spec := specs[idx]
			result, err := querySnapshot(ctx, spec)
			results[idx] = snapshotQueryResult{spec: spec, result: result, err: err}
		}(i)
	}
	wg.Wait()
	return results
}

func querySnapshot(ctx context.Context, spec snapshotQuerySpec) (*monitorapi.MetricsQueryResult, error) {
	groupBy := make([]monitorapi.MetricQueryPart, 0, len(spec.GroupBy))
	for _, tag := range spec.GroupBy {
		groupBy = append(groupBy, monitorapi.MetricQueryPart{
			Type:   "tag",
			Params: []string{tag},
		})
	}
	input := &monitorapi.MetricQueryInput{
		From:     snapshotFrom,
		To:       snapshotTo,
		Scope:    "system",
		Interval: snapshotInterval,
		MetricQuery: []*monitorapi.AlertQuery{
			{
				Model: monitorapi.MetricQuery{
					Database:    "telegraf",
					Measurement: spec.Measurement,
					Selects: []monitorapi.MetricQuerySelect{
						monitorapi.NewMetricQuerySelect(
							monitorapi.NewMetricQueryPartField(spec.Field),
							monitorapi.NewMetricQueryPartFunc("mean"),
							monitorapi.NewMetricQueryPartAS(spec.Key),
						),
					},
					Tags:    spec.Tags,
					GroupBy: groupBy,
				},
				From: snapshotFrom,
				To:   snapshotTo,
			},
		},
		SkipCheckSeries: true,
	}
	data := jsonutils.Marshal(input).(*jsonutils.JSONDict)
	signature := monitorapi.DigestQuerySignature(data)
	data.Set("signature", jsonutils.NewString(signature))

	session := auth.GetAdminSession(ctx, consts.GetRegion())
	resp, err := monitormod.UnifiedMonitorManager.PerformClassAction(session, "query", data)
	if err != nil {
		return nil, errors.Wrap(err, "PerformClassAction query")
	}
	result := new(monitorapi.MetricsQueryResult)
	if err := resp.Unmarshal(result); err != nil {
		return nil, errors.Wrap(err, "Unmarshal MetricsQueryResult")
	}
	return result, nil
}

func latestMB(result *monitorapi.MetricsQueryResult) *int64 {
	if result == nil || len(result.Series) == 0 {
		return nil
	}
	value, ok := latestPointValue(result.Series[0])
	if !ok {
		return nil
	}
	mb := int64(math.Round(value))
	return &mb
}

func latestBySeriesTag(result *monitorapi.MetricsQueryResult, tagKey string) map[string]int64 {
	ret := map[string]int64{}
	if result == nil {
		return ret
	}
	for _, series := range result.Series {
		if series == nil || series.Tags == nil {
			continue
		}
		id := series.Tags[tagKey]
		if id == "" {
			continue
		}
		value, ok := latestPointValue(series)
		if !ok {
			continue
		}
		ret[id] = int64(math.Round(value))
	}
	return ret
}

func latestPointValue(series *monitorapi.TimeSeries) (float64, bool) {
	if series == nil {
		return 0, false
	}
	var latestTS int64
	var latestVal float64
	found := false
	for _, point := range series.Points {
		if len(point) < 2 || point[0] == nil {
			continue
		}
		ts := int64(point.Timestamp())
		if ts <= 0 {
			continue
		}
		if !found || ts >= latestTS {
			found = true
			latestTS = ts
			latestVal = point.Value()
		}
	}
	return latestVal, found
}
