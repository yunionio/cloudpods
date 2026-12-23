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

package lockman

import (
	"context"
	"fmt"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"

	"yunion.io/x/log"
)

type ILockedClass interface {
	Keyword() string
}

type ILockedObject interface {
	ILockedClass
	GetId() string
}

type ILockManager interface {
	LockKey(ctx context.Context, key string)
	UnlockKey(ctx context.Context, key string)

	LockClass(ctx context.Context, manager ILockedClass, projectId string)
	ReleaseClass(ctx context.Context, manager ILockedClass, projectId string)
	LockObject(ctx context.Context, model ILockedObject)
	ReleaseObject(ctx context.Context, model ILockedObject)
	LockRawObject(ctx context.Context, resName string, resId string)
	ReleaseRawObject(ctx context.Context, resName string, resId string)
	LockJointObject(ctx context.Context, model ILockedObject, model2 ILockedObject)
	ReleaseJointObject(ctx context.Context, model ILockedObject, model2 ILockedObject)
}

func getClassKey(manager ILockedClass, projectId string) string {
	// assert(getattr(cls, '_resource_name_', None) is not None)
	// return '%s-%s' % (cls._resource_name_, user_cred.tenant_id)
	return fmt.Sprintf("%s-%s", manager.Keyword(), projectId)
}

func getObjectKey(model ILockedObject) string {
	// assert(getattr(obj, '_resource_name_', None) is not None)
	// assert(getattr(obj, 'id', None) is not None)
	// return '%s-%s' % (obj._resource_name_, obj.id)
	return getRawObjectKey(model.Keyword(), model.GetId())
}

func getRawObjectKey(resName string, resId string) string {
	return fmt.Sprintf("%s-%s", resName, resId)
}

func getJointObjectKey(model ILockedObject, model2 ILockedObject) string {
	// def _get_joint_object_key(self, obj1, obj2, user_cred):
	// return '%s-%s' % (self._get_object_key(obj1, user_cred),
	//		self._get_object_key(obj2, user_cred))
	return fmt.Sprintf("%s-%s", getObjectKey(model), getObjectKey(model2))
}

var _lockman ILockManager

func Init(man ILockManager) {
	_lockman = man
}

// lockmanPkgPrefix matches the functions of this package: checkContext,
// lockCallSite and the Lock*/Release* wrappers below. The call-site walk
// skips them so that the reported call site is the actual caller of the
// lock API.
const lockmanPkgPrefix = "yunion.io/x/onecloud/pkg/cloudcommon/db/lockman."

// lockCallSiteDepth is the number of frames outside the lock manager that
// lockCallSite includes in the dedup key.
const lockCallSiteDepth = 4

// backgroundCtxWarned remembers the locking paths that were already
// reported, keyed by the offending context kind and the call site that
// took the lock.
var backgroundCtxWarned sync.Map

// lockCallSite returns a stable identifier for the code path that reached
// checkContext: the first lockCallSiteDepth stack frames outside the lock
// manager itself -- the actual caller of Lock*/Release* and its callers --
// formatted as "function\n\tfile:line" per frame.
//
// A full debug.Stack() dump cannot serve as the dedup key: it embeds the
// goroutine id (monotonic, never reused) and, on recent Go versions, the
// live values of the locked model's argument slots (printArgs in
// runtime/traceback.go), so every lock produced a distinct key and
// backgroundCtxWarned grew without bound (~1-3KB per entry, never
// deleted). The frames are stable per call chain, so each chain is
// reported exactly once.
//
// More than one frame is kept on purpose: business code usually locks
// through shared helpers (e.g. SetValuesWithLog), and a single-frame key
// would report only the first business path through such a helper,
// masking the rest. The frame count is bounded, so the map stays bounded
// too. Frames from _test.go files of this package are kept so that tests
// can observe the walk.
func lockCallSite() string {
	var pcs [16]uintptr
	// skip=1 skips runtime.Callers itself; the walk below skips this
	// package's frames.
	n := runtime.Callers(1, pcs[:])
	frames := runtime.CallersFrames(pcs[:n])
	var sb strings.Builder
	count := 0
	for count < lockCallSiteDepth {
		frame, more := frames.Next()
		if !strings.HasPrefix(frame.Function, lockmanPkgPrefix) ||
			strings.HasSuffix(frame.File, "_test.go") {
			if count > 0 {
				sb.WriteByte('\n')
			}
			fmt.Fprintf(&sb, "%s\n\t%s:%d", frame.Function, frame.File, frame.Line)
			count++
		}
		if !more {
			break
		}
	}
	if count == 0 {
		return "unknown"
	}
	return sb.String()
}

func checkContext(ctx context.Context) {
	kind := ""
	if ctx == context.Background() {
		kind = "Background"
	} else if ctx == context.TODO() {
		kind = "TODO"
	} else {
		return
	}
	// internal workers (taskman tasks, tickers) legitimately lock objects
	// without an incoming request context; dumping every goroutine of the
	// process on each such lock turned this into a production log flood
	// (thousands of full dumps per process). Report each distinct locking
	// path once, with the current goroutine stack only.
	site := lockCallSite()
	if _, seen := backgroundCtxWarned.LoadOrStore(kind+"\n"+site, true); !seen {
		log.Warningf("[!!!WARNING!!!] lock context of %s!\n%s", kind, debug.Stack())
	}
}

func LockClass(ctx context.Context, manager ILockedClass, projectId string) {
	checkContext(ctx)
	_lockman.LockClass(ctx, manager, projectId)
}

func ReleaseClass(ctx context.Context, manager ILockedClass, projectId string) {
	checkContext(ctx)
	_lockman.ReleaseClass(ctx, manager, projectId)
}

func LockObject(ctx context.Context, model ILockedObject) {
	checkContext(ctx)
	_lockman.LockObject(ctx, model)
}

func ReleaseObject(ctx context.Context, model ILockedObject) {
	checkContext(ctx)
	_lockman.ReleaseObject(ctx, model)
}

func LockRawObject(ctx context.Context, resName string, resId string) {
	checkContext(ctx)
	_lockman.LockRawObject(ctx, resName, resId)
}

func ReleaseRawObject(ctx context.Context, resName string, resId string) {
	checkContext(ctx)
	_lockman.ReleaseRawObject(ctx, resName, resId)
}

func LockJointObject(ctx context.Context, model ILockedObject, model2 ILockedObject) {
	checkContext(ctx)
	_lockman.LockJointObject(ctx, model, model2)
}

func ReleaseJointObject(ctx context.Context, model ILockedObject, model2 ILockedObject) {
	checkContext(ctx)
	_lockman.ReleaseJointObject(ctx, model, model2)
}
