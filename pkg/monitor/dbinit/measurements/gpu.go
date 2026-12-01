package measurements

import "yunion.io/x/onecloud/pkg/apis/monitor"

var gpu = SMeasurement{
	Context: []SMonitorContext{
		{
			Name:         "gpu",
			DisplayName:  "GPU usage",
			ResourceType: monitor.METRIC_RES_TYPE_HOST,
			Database:     monitor.METRIC_DATABASE_TELE,
		},
		{
			Name:         "agent_gpu",
			DisplayName:  "GPU usage",
			ResourceType: monitor.METRIC_RES_TYPE_AGENT,
			Database:     monitor.METRIC_DATABASE_TELE,
		},
	},
	Metrics: []SMetric{
		{
			"utilization_gpu", "GPU utilization", monitor.METRIC_UNIT_PERCENT,
		},
		{
			"utilization_memory", "GPU memory utilization", monitor.METRIC_UNIT_PERCENT,
		},
		{
			"temperature_gpu", "GPU temperature", "",
		},
		{
			"power_draw", "GPU power draw", "",
		},
	},
}
