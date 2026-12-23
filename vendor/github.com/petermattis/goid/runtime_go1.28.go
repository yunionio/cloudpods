//go:build gc && go1.28
// +build gc,go1.28

package goid

type stack struct {
	lo uintptr
	hi uintptr
}

type gobuf struct {
	sp   uintptr
	pc   uintptr
	g    uintptr
	ctxt uintptr
	lr   uintptr
	bp   uintptr
}

type g struct {
	stack       stack
	stackguard0 uintptr
	stackguard1 uintptr

	_panic       uintptr
	_defer       uintptr
	m            uintptr
	sched        gobuf
	syscallsp    uintptr
	syscallpc    uintptr
	syscallbp    uintptr
	stktopsp     uintptr
	param        uintptr
	atomicstatus uint32
	// trace is runtime.gTraceState: statusTraced [3]atomic.Uint8 and
	// seq [2]uint32. It replaced stackLock ahead of goid in go1.28.
	traceStatusTraced [3]uint8
	traceSeq          [2]uint32
	goid              int64 // Here it is!
}
