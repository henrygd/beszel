package utils

import (
	"fmt"
	"log/slog"
	"runtime/debug"
)

// SafeGo runs fn in a new goroutine, recovering from any panic it raises.
//
// A panic in a detached goroutine cannot be recovered by its parent and takes
// the whole process down with it. Background work such as metric collection or
// alert delivery is not worth crashing the hub over, so every detached
// goroutine that touches the database or the app should go through here.
func SafeGo(task string, fn func()) {
	go func() {
		defer RecoverPanic(task)
		fn()
	}()
}

// SafeCall runs fn and returns a panic it raises as an error, for callers that
// need to react to the failure rather than only survive it, such as marking a
// system down. The stack is logged here because the returned error cannot carry
// it; callers log the error through their usual path as well.
func SafeCall(task string, fn func() error) (err error) {
	defer func() {
		if r := recover(); r != nil {
			logPanic(task, r)
			err = fmt.Errorf("recovered from panic in %s: %v", task, r)
		}
	}()
	return fn()
}

// RecoverPanic stops a panic from unwinding further and logs it. It only works
// when deferred directly (defer RecoverPanic("task")), because recover has no
// effect anywhere else. It covers goroutines that SafeGo cannot start, such as
// those run by sync.WaitGroup.Go or time.AfterFunc.
func RecoverPanic(task string) {
	if r := recover(); r != nil {
		logPanic(task, r)
	}
}

// logPanic reports a recovered panic together with the stack that raised it,
// so it has to be called from the deferred function that recovered, while the
// panicking frames are still on the stack.
//
// Panics are reported with the package-level slog rather than app.Logger()
// on purpose: PocketBase writes its logs to the database, and the most likely
// reason a background task panics is that the database is being torn down
// underneath it. stderr is the only sink that still works at that point.
func logPanic(task string, r any) {
	slog.Error("recovered from panic",
		"task", task,
		"panic", r,
		"stack", string(debug.Stack()),
	)
}
