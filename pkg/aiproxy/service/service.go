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

package service

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"yunion.io/x/log"
	_ "yunion.io/x/sqlchemy/backends"

	"yunion.io/x/onecloud/pkg/aiproxy/chatlog"
	"yunion.io/x/onecloud/pkg/aiproxy/handlers"
	"yunion.io/x/onecloud/pkg/aiproxy/langfuse"
	"yunion.io/x/onecloud/pkg/aiproxy/models"
	"yunion.io/x/onecloud/pkg/aiproxy/options"
	apolicy "yunion.io/x/onecloud/pkg/aiproxy/policy"
	"yunion.io/x/onecloud/pkg/aiproxy/requestlog"
	"yunion.io/x/onecloud/pkg/aiproxy/requestlog/s3jsonl"
	api "yunion.io/x/onecloud/pkg/apis/aiproxy"
	"yunion.io/x/onecloud/pkg/cloudcommon"
	app_common "yunion.io/x/onecloud/pkg/cloudcommon/app"
	"yunion.io/x/onecloud/pkg/cloudcommon/cronman"
	"yunion.io/x/onecloud/pkg/cloudcommon/db"
	"yunion.io/x/onecloud/pkg/cloudcommon/db/cachesync"
	"yunion.io/x/onecloud/pkg/cloudcommon/db/taskman"
	common_options "yunion.io/x/onecloud/pkg/cloudcommon/options"
)

func StartService() {
	opts := &options.Options
	commonOpts := &opts.CommonOptions
	dbOpts := &opts.DBOptions
	baseOpts := &opts.BaseOptions
	common_options.ParseOptions(opts, os.Args, "aiproxy.conf", api.SERVICE_TYPE)
	apolicy.Init()
	if err := models.InitLocalProxyNodeId(opts, opts.IsSlaveNode); err != nil {
		log.Fatalf("init local proxy node id: %v", err)
	}
	requestLogStore, err := buildRequestLogStore(opts)
	if err != nil {
		log.Fatalf("configure request log store: %v", err)
	}
	requestlog.Configure(requestLogStore, requestlog.Config{
		Enabled:       opts.APILogEnabled && opts.APILogUploadEnabled,
		FlushInterval: time.Duration(opts.APILogUploadIntervalSeconds) * time.Second,
	})
	configureLangfuse := func(o *options.SAiProxyOptions) {
		langfuse.Configure(langfuse.Options{
			Enabled:   o.LangfuseEnabled,
			BaseURL:   o.LangfuseBaseURL,
			PublicKey: o.LangfusePublicKey,
			SecretKey: o.LangfuseSecretKey,
			ProjectID: o.LangfuseProjectID,
		})
	}
	configureLangfuse(opts)
	chatlog.AfterWrite = langfuse.Emit
	defer langfuse.Close()
	uploadCtx, stopUpload := context.WithCancel(context.Background())
	defer stopUpload()
	requestlog.Start(uploadCtx)

	app_common.InitAuth(commonOpts, func() {
		log.Infof("Auth complete!!")
	})
	common_options.StartOptionManager(opts, opts.ConfigSyncPeriodSeconds, api.SERVICE_TYPE, api.SERVICE_VERSION, func(oldO, newO interface{}) bool {
		changed := options.OnOptionsChange(oldO, newO)
		oldOpts := oldO.(*options.SAiProxyOptions)
		newOpts := newO.(*options.SAiProxyOptions)
		if oldOpts.LangfuseEnabled != newOpts.LangfuseEnabled ||
			oldOpts.LangfuseBaseURL != newOpts.LangfuseBaseURL ||
			oldOpts.LangfusePublicKey != newOpts.LangfusePublicKey ||
			oldOpts.LangfuseSecretKey != newOpts.LangfuseSecretKey ||
			oldOpts.LangfuseProjectID != newOpts.LangfuseProjectID {
			configureLangfuse(newOpts)
			changed = true
		}
		return changed
	})

	app := app_common.InitApp(&opts.BaseOptions, false)

	cloudcommon.InitDB(dbOpts)
	handlers.InitHandlers(app, opts.IsSlaveNode)

	if opts.IsSlaveNode {
		if !db.CheckSync(false, dbOpts.EnableDBChecksumTables, dbOpts.DBChecksumSkipInit) {
			log.Fatalf("database schema not in sync!")
		}
		if dbOpts.ExitAfterDBInit {
			log.Infof("Exiting after db initialization ...")
			os.Exit(0)
		}
		db.AppDBInit(app)
		startSlaveNodeRegisterLoop(opts)
	} else {
		db.EnsureAppSyncDB(app, dbOpts, models.InitDB)
	}
	defer cloudcommon.CloseDB()

	if !opts.IsSlaveNode {
		err := taskman.TaskManager.InitializeData()
		if err != nil {
			log.Fatalf("TaskManager.InitializeData fail %s", err)
		}

		cachesync.StartTenantCacheSync(opts.TenantCacheExpireSeconds)

		cron := cronman.InitCronJobManager(true, opts.CronJobWorkerCount, opts.TimeZone)
		cron.AddJobAtIntervalsWithStartRun("TaskCleanupJob", time.Duration(options.Options.TaskArchiveIntervalMinutes)*time.Minute, taskman.TaskManager.TaskCleanupJob, true)

		cron.Start()
		defer cron.Stop()
	}

	app_common.ServeForeverWithCleanup(app, baseOpts, func() {
		stopUpload()
		flushCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		if err := requestlog.Flush(flushCtx); err != nil {
			log.Errorf("flush aiproxy chat log: %v", err)
		}
		cancel()
		cloudcommon.CloseDB()
	})
}

func buildRequestLogStore(opts *options.SAiProxyOptions) (requestlog.Store, error) {
	backend := strings.ToLower(strings.TrimSpace(opts.APILogStore))
	switch backend {
	case "", "s3", "s3jsonl":
		return s3jsonl.New(s3jsonl.Options{
			Enabled:               opts.APILogEnabled,
			LocalDir:              opts.APILogLocalDir,
			UploadEnabled:         opts.APILogUploadEnabled,
			UploadIntervalSeconds: opts.APILogUploadIntervalSeconds,
			SegmentMinutes:        opts.APILogSegmentMinutes,
			S3Endpoint:            opts.APILogS3Endpoint,
			S3AccessKey:           opts.APILogS3AccessKey,
			S3SecretKey:           opts.APILogS3SecretKey,
			S3Bucket:              opts.APILogS3Bucket,
			S3Secure:              opts.APILogS3Secure,
			S3Prefix:              opts.APILogS3Prefix,
			Instance:              models.CurrentProxyNodeId(),
		}), nil
	default:
		return nil, fmt.Errorf("unsupported API log store backend %q", opts.APILogStore)
	}
}
