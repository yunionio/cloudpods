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

package options

import (
	common_options "yunion.io/x/onecloud/pkg/cloudcommon/options"
)

type SAiProxyOptions struct {
	common_options.CommonOptions
	common_options.DBOptions

	AdvertiseAddress             string `help:"Standby node address advertised to clients, e.g. http://10.0.0.2:30889; default derives from bind address or local NIC IP and port" default:""`
	NodeHeartbeatIntervalSeconds int    `help:"Interval in seconds for standby node registration heartbeat" default:"60"`

	APILogEnabled               bool   `help:"Enable OpenAI API request JSONL logs" default:"true"`
	APILogStore                 string `help:"API request log storage backend (s3jsonl)" default:"s3jsonl"`
	APILogLocalDir              string `help:"Local directory for API JSONL logs" default:"/tmp/aiproxy-apilog"`
	APILogUploadEnabled         bool   `help:"Upload API logs to S3" default:"true"`
	APILogUploadIntervalSeconds int    `help:"API log upload interval in seconds" default:"10"`
	APILogSegmentMinutes        int    `help:"API log file segment duration in minutes" default:"60"`
	APILogS3Endpoint            string `help:"S3 endpoint for API log upload" default:"http://monitor-minio.onecloud-monitoring.svc:9000"`
	APILogS3AccessKey           string `help:"S3 access key for API log upload" default:"monitor-admin"`
	APILogS3SecretKey           string `help:"S3 secret key for API log upload" default:"monitor-admin"`
	APILogS3Bucket              string `help:"S3 bucket for API log upload" default:"aiproxy-log"`
	APILogS3Secure              bool   `help:"Use HTTPS for S3 endpoint without scheme" default:"false"`
	APILogS3Prefix              string `help:"S3 object key prefix for API logs" default:""`

	// Langfuse OTLP export (Langfuse v4 events_only requires /api/public/otel).
	LangfuseEnabled   bool   `help:"Export aiproxy request logs to Langfuse via OTLP" default:"false"`
	LangfuseBaseURL   string `help:"Langfuse base URL, e.g. http://192.168.123.99:3000" default:""`
	LangfusePublicKey string `help:"Langfuse public key (pk-lf-...) or project id used as Basic Auth username" default:""`
	LangfuseSecretKey string `help:"Langfuse secret key (sk-lf-...)" default:""`
	LangfuseProjectID string `help:"Langfuse project id for OTEL header langfuse-project-id; defaults to public key when it is not pk-lf-*" default:""`
}

var (
	Options SAiProxyOptions
)

func OnOptionsChange(oldO, newO interface{}) bool {
	oldOpts := oldO.(*SAiProxyOptions)
	newOpts := newO.(*SAiProxyOptions)

	changed := false
	if common_options.OnCommonOptionsChange(&oldOpts.CommonOptions, &newOpts.CommonOptions) {
		changed = true
	}
	if common_options.OnDBOptionsChange(&oldOpts.DBOptions, &newOpts.DBOptions) {
		changed = true
	}
	return changed
}
