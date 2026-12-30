// Copyright 2019 Yunion
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package models

import (
	"github.com/influxdata/promql/v2/pkg/labels"
	"github.com/zexi/influxql-to-metricsql/converter/translator"

	"yunion.io/x/pkg/util/sets"

	"yunion.io/x/onecloud/pkg/apis/monitor"
	"yunion.io/x/onecloud/pkg/hostman/hostinfo/hostconsts"
)

const cloudAccountBalanceMeasurement = "cloudaccount_balance"

var (
	// hiddenMeasurementTagKeys are hidden from the metric-measurement tag list.
	// status is intentionally not in this list: it is a user-visible tag for
	// metric-measurement (see commit "not filter status tag key").
	hiddenMeasurementTagKeys = sets.NewString(
		"source", hostconsts.TELEGRAF_TAG_KEY_HOST_TYPE, hostconsts.TELEGRAF_TAG_KEY_RES_TYPE,
		"is_vm", "os_type", hostconsts.TELEGRAF_TAG_KEY_PLATFORM, hostconsts.TELEGRAF_TAG_KEY_HYPERVISOR,
		"domain_name", "region", "ips", "vip", "vip_eip", "eip", "eip_mode",
		labels.MetricName, translator.UNION_RESULT_NAME,
	)

	// hiddenSeriesTagKeys are hidden from the tags of query result series.
	hiddenSeriesTagKeys = sets.NewString(
		"source", "status", hostconsts.TELEGRAF_TAG_KEY_HOST_TYPE, hostconsts.TELEGRAF_TAG_KEY_RES_TYPE,
		"is_vm", "os_type", "domain_name", "region",
		labels.MetricName, translator.UNION_RESULT_NAME,
	)

	// measurementKeepTagKeys overrides the global hidden tag lists for
	// measurement-specific business tags. For example, cloudaccount_balance
	// uses status to distinguish connected/disconnected balance series.
	measurementKeepTagKeys = map[string]sets.String{
		cloudAccountBalanceMeasurement: sets.NewString("status"),
	}
)

func shouldKeepMeasurementTag(measurement, tag string) bool {
	keepTags, ok := measurementKeepTagKeys[measurement]
	if !ok {
		return false
	}
	return keepTags.Has(tag)
}

func shouldKeepSeriesTag(measurements sets.String, tag string) bool {
	for measurement := range measurements {
		if shouldKeepMeasurementTag(measurement, tag) {
			return true
		}
	}
	return false
}

func filterMeasurementTagKeys(output *monitor.InfluxMeasurement) {
	for tag := range hiddenMeasurementTagKeys {
		if _, ok := output.TagValue[tag]; ok && !shouldKeepMeasurementTag(output.Measurement, tag) {
			delete(output.TagValue, tag)
		}
	}
}

func filterSeriesTagKeys(serie *monitor.TimeSeries, measurements sets.String) {
	for tag := range hiddenSeriesTagKeys {
		if _, ok := serie.Tags[tag]; ok && !shouldKeepSeriesTag(measurements, tag) {
			delete(serie.Tags, tag)
		}
	}
}
