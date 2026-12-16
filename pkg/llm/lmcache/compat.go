package lmcache

import (
	"fmt"
	"strconv"
	"strings"

	"yunion.io/x/log"
)

const (
	// MinEngineVersion is the lowest vLLM that can load the LMCache-shipped
	// MP connector via kv_connector_module_path.
	MinEngineVersion = "0.20.0"

	// MinCacheVersion is the lowest lmcache that accepts `--transport zmq`.
	// The engine connector pins the ZMQ transport (`tcp://` host prefix), and
	// 0.5.5 is the first release exposing the flag (0.5.9 flips the default to
	// gRPC, so an older server without the flag cannot be pinned).
	MinCacheVersion = "0.5.5"

	// MPConnectorModulePath is the external connector module for vLLM >= 0.20.
	MPConnectorModulePath = "lmcache.integration.vllm.lmcache_mp_connector"
)

// Compatible reports whether a vLLM BackendVersion may attach to an lmcache
// server of lmcacheVersion.
//
// The engine version is optional: many deployments use `latest`/`nightly`
// images whose tag carries no vLLM version. In that case the pairing is
// allowed with a warning and verified at engine start instead of blocking
// deployment creation. The cache version is always required and must be
// >= MinCacheVersion.
func Compatible(engineVersion, lmcacheVersion string) error {
	engMaj, engMin, engPatch, engOK := parseVersion(engineVersion)
	if engOK {
		if lessThan(engMaj, engMin, engPatch, 0, 20, 0) {
			return fmt.Errorf("vLLM %s is below minimum %s for shared KV cache (external LMCacheMPConnector required)",
				formatVersion(engMaj, engMin, engPatch), MinEngineVersion)
		}
	} else {
		log.Warningf("lmcache: engine backend_version %q is unknown; assuming vLLM >= %s and checking at engine start",
			strings.TrimSpace(engineVersion), MinEngineVersion)
	}

	lcMaj, lcMin, lcPatch, lcOK := parseVersion(lmcacheVersion)
	if !lcOK {
		return fmt.Errorf("cache version %q is required and must be parseable", strings.TrimSpace(lmcacheVersion))
	}
	if lessThan(lcMaj, lcMin, lcPatch, 0, 5, 5) {
		return fmt.Errorf("cache version %s is below minimum %s (the server must accept --transport %s)",
			formatVersion(lcMaj, lcMin, lcPatch), MinCacheVersion, "zmq")
	}

	// The engine floor above already rejects vLLM < 0.20, so only versions
	// outside the documented bands need a warning here.
	if engOK && !(engMaj == 0 && engMin >= 20 && engMin <= 22) && !(engMaj > 0 || (engMaj == 0 && engMin >= 23)) {
		log.Warningf("lmcache: unverified pairing vLLM %s + lmcache %s",
			formatVersion(engMaj, engMin, engPatch), formatVersion(lcMaj, lcMin, lcPatch))
	}
	return nil
}

// ParseProbeVersion extracts a semver-ish version from probe command stdout.
// It scans lines and returns the first parseable token (e.g. "0.5.1").
func ParseProbeVersion(stdout string) (string, error) {
	for _, line := range strings.Split(stdout, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		// Prefer a trailing token that looks like a version.
		fields := strings.Fields(line)
		for i := len(fields) - 1; i >= 0; i-- {
			cand := strings.Trim(fields[i], ",;")
			if maj, min, pat, ok := parseVersion(cand); ok {
				return formatVersion(maj, min, pat), nil
			}
		}
		if maj, min, pat, ok := parseVersion(line); ok {
			return formatVersion(maj, min, pat), nil
		}
	}
	return "", fmt.Errorf("no parseable lmcache version in probe output %q", strings.TrimSpace(stdout))
}

func parseVersion(version string) (major, minor, patch int, ok bool) {
	v := strings.ToLower(strings.TrimSpace(version))
	v = strings.TrimPrefix(v, "v")
	if v == "" {
		return 0, 0, 0, false
	}
	if idx := strings.IndexAny(v, "-+"); idx >= 0 {
		v = v[:idx]
	}
	parts := strings.Split(v, ".")
	if len(parts) < 2 {
		return 0, 0, 0, false
	}
	majorPart := stripLeadingDigits(parts[0])
	minorPart := stripLeadingDigits(parts[1])
	if majorPart == "" || minorPart == "" {
		return 0, 0, 0, false
	}
	maj, err := strconv.Atoi(majorPart)
	if err != nil {
		return 0, 0, 0, false
	}
	min, err := strconv.Atoi(minorPart)
	if err != nil {
		return 0, 0, 0, false
	}
	pat := 0
	if len(parts) >= 3 {
		if p := stripLeadingDigits(parts[2]); p != "" {
			if n, err := strconv.Atoi(p); err == nil {
				pat = n
			}
		}
	}
	return maj, min, pat, true
}

func stripLeadingDigits(s string) string {
	end := 0
	for end < len(s) && s[end] >= '0' && s[end] <= '9' {
		end++
	}
	return s[:end]
}

func lessThan(aMaj, aMin, aPat, bMaj, bMin, bPat int) bool {
	if aMaj != bMaj {
		return aMaj < bMaj
	}
	if aMin != bMin {
		return aMin < bMin
	}
	return aPat < bPat
}

func formatVersion(maj, min, pat int) string {
	return fmt.Sprintf("%d.%d.%d", maj, min, pat)
}
