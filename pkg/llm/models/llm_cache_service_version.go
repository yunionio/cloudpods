package models

import (
	"context"
	"fmt"
	"strings"

	"yunion.io/x/jsonutils"
	"yunion.io/x/log"
	"yunion.io/x/pkg/errors"

	computeapi "yunion.io/x/onecloud/pkg/apis/compute"
	api "yunion.io/x/onecloud/pkg/apis/llm"
	"yunion.io/x/onecloud/pkg/cloudcommon/db"
	"yunion.io/x/onecloud/pkg/llm/lmcache"
	llmutil "yunion.io/x/onecloud/pkg/llm/utils"
	"yunion.io/x/onecloud/pkg/mcclient"
	"yunion.io/x/onecloud/pkg/mcclient/auth"
	"yunion.io/x/onecloud/pkg/mcclient/modules/compute"
	"yunion.io/x/onecloud/pkg/util/logclient"
)

const cacheVersionProbeExecTimeout = 60

// cacheServiceVersionAttachable rejects attach when version probe is not ready.
func cacheServiceVersionAttachable(svc *SLLMCacheService) error {
	if svc == nil {
		return errors.Errorf("cache service is nil")
	}
	if svc.VersionProbeStatus != api.LLM_CACHE_VERSION_PROBE_READY || strings.TrimSpace(svc.Version) == "" {
		msg := strings.TrimSpace(svc.VersionProbeMessage)
		if msg == "" {
			msg = "cache service version is not ready; wait for containers to start and version probe to finish"
		}
		return errors.Error(msg)
	}
	return nil
}

// ProbeCacheServiceVersion execs into a RUNNING server instance and backfills
// cache_service.version / version_probe_*. No-op when already ready or no
// running server is available yet.
func ProbeCacheServiceVersion(ctx context.Context, userCred mcclient.TokenCredential, svc *SLLMCacheService) error {
	if svc == nil {
		return nil
	}
	if svc.VersionProbeStatus == api.LLM_CACHE_VERSION_PROBE_READY && strings.TrimSpace(svc.Version) != "" {
		return nil
	}

	inst, err := findRunningCacheServer(svc.Id)
	if err != nil {
		return errors.Wrap(err, "find running cache server")
	}
	if inst == nil || strings.TrimSpace(inst.CmpId) == "" {
		logProbeCacheVersion(ctx, userCred, svc, "probe_skip_no_server", map[string]string{}, true)
		return nil
	}

	logProbeCacheVersion(ctx, userCred, svc, "probe_start", map[string]string{
		"instance_id": inst.Id,
		"server_id":   inst.CmpId,
	}, true)

	containerId, err := firstContainerIDByGuest(ctx, inst.CmpId)
	if err != nil {
		return markCacheVersionProbeFailed(ctx, userCred, svc, err)
	}

	stdout, stderr, exitCode, err := execLMCacheVersionProbe(ctx, containerId)
	if err != nil {
		return markCacheVersionProbeFailed(ctx, userCred, svc, err)
	}
	if exitCode != 0 && strings.TrimSpace(stdout) == "" {
		msg := strings.TrimSpace(stderr)
		if msg == "" {
			msg = fmt.Sprintf("version probe exit_code=%d", exitCode)
		}
		return markCacheVersionProbeFailed(ctx, userCred, svc, errors.Error(msg))
	}

	version, err := lmcache.ParseProbeVersion(stdout)
	if err != nil {
		return markCacheVersionProbeFailed(ctx, userCred, svc, err)
	}

	_, err = db.Update(svc, func() error {
		svc.Version = version
		svc.VersionProbeStatus = api.LLM_CACHE_VERSION_PROBE_READY
		svc.VersionProbeMessage = ""
		return nil
	})
	if err != nil {
		return errors.Wrap(err, "update cache_service version")
	}
	logProbeCacheVersion(ctx, userCred, svc, "probe_complete", map[string]string{
		"version":     version,
		"instance_id": inst.Id,
		"server_id":   inst.CmpId,
	}, true)
	return nil
}

func firstContainerIDByGuest(ctx context.Context, guestId string) (string, error) {
	s := auth.GetAdminSession(ctx, "")
	resp, err := compute.Containers.List(s, jsonutils.Marshal(map[string]string{
		"guest_id": guestId,
		"scope":    "max",
	}))
	if err != nil {
		return "", errors.Wrap(err, "Containers.List")
	}
	if len(resp.Data) == 0 {
		return "", errors.Errorf("cache server %s has no containers", guestId)
	}
	ctr := computeapi.SContainer{}
	if err := resp.Data[0].Unmarshal(&ctr); err != nil {
		return "", errors.Wrap(err, "unmarshal container")
	}
	if strings.TrimSpace(ctr.Id) == "" {
		return "", errors.Errorf("cache server %s container id empty", guestId)
	}
	return ctr.Id, nil
}

func execLMCacheVersionProbe(ctx context.Context, containerId string) (stdout, stderr string, exitCode int, err error) {
	cmd := `python3 -c 'import importlib.metadata as m; print(m.version("lmcache"))' 2>/dev/null || python3 -c 'import lmcache; print(getattr(lmcache,"__version__",""))' 2>/dev/null || (lmcache --version 2>/dev/null | head -1)`
	input := &computeapi.ContainerExecSyncInput{
		Command: []string{"sh", "-lc", cmd},
		Timeout: cacheVersionProbeExecTimeout,
	}
	resp, err := llmutil.ExecSyncContainer(ctx, containerId, input)
	if err != nil {
		return "", "", -1, err
	}
	out := computeapi.ContainerExecSyncResponse{}
	if err := resp.Unmarshal(&out); err != nil {
		return "", "", -1, errors.Wrap(err, "unmarshal exec-sync")
	}
	return out.Stdout, out.Stderr, int(out.ExitCode), nil
}

func markCacheVersionProbeFailed(ctx context.Context, userCred mcclient.TokenCredential, svc *SLLMCacheService, probeErr error) error {
	msg := truncateCacheProbeMsg(probeErr.Error(), 480)
	_, err := db.Update(svc, func() error {
		svc.VersionProbeStatus = api.LLM_CACHE_VERSION_PROBE_FAILED
		svc.VersionProbeMessage = msg
		return nil
	})
	if err != nil {
		log.Errorf("mark cache_service %s version probe failed: %v", svc.Id, err)
	}
	logProbeCacheVersion(ctx, userCred, svc, "probe_failed", map[string]string{
		"err": msg,
	}, false)
	return nil
}

func logProbeCacheVersion(ctx context.Context, userCred mcclient.TokenCredential, svc *SLLMCacheService, stage string, extra map[string]string, success bool) {
	if extra == nil {
		extra = map[string]string{}
	}
	extra["stage"] = stage
	notes := jsonutils.Marshal(extra)
	db.OpsLog.LogEvent(svc, logclient.ACT_PROBE_CACHE_VERSION, notes, userCred)
	logclient.AddActionLogWithContext(ctx, svc, logclient.ACT_PROBE_CACHE_VERSION, notes, userCred, success)
}

func truncateCacheProbeMsg(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}
