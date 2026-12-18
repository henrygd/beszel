//go:build testing

package utils

import (
	"errors"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSafeGoRunsFn(t *testing.T) {
	var wg sync.WaitGroup
	wg.Add(1)

	ran := false
	SafeGo("test task", func() {
		defer wg.Done()
		ran = true
	})
	wg.Wait()

	assert.True(t, ran, "expected fn to run")
}

// A panic in a detached goroutine cannot be recovered by its parent, so without
// SafeGo it takes the whole process down. Reaching the end of these subtests at
// all is the assertion.
func TestSafeGoRecoversPanic(t *testing.T) {
	t.Run("explicit panic", func(t *testing.T) {
		var wg sync.WaitGroup
		wg.Add(1)
		SafeGo("panicking task", func() {
			defer wg.Done()
			panic("boom")
		})
		wg.Wait()
	})

	t.Run("nil map write", func(t *testing.T) {
		var wg sync.WaitGroup
		wg.Add(1)
		SafeGo("nil map task", func() {
			defer wg.Done()
			var m map[string]string
			m["key"] = "value"
		})
		wg.Wait()
	})

	t.Run("nil pointer dereference", func(t *testing.T) {
		var wg sync.WaitGroup
		wg.Add(1)
		SafeGo("nil deref task", func() {
			defer wg.Done()
			type row struct{ name string }
			var r *row
			_ = r.name
		})
		wg.Wait()
	})
}

// sync.WaitGroup.Go re-panics instead of calling Done when its function panics,
// so the recovery has to happen inside that function for Wait to return.
func TestRecoverPanicInsideWaitGroupGo(t *testing.T) {
	var wg sync.WaitGroup
	wg.Go(func() {
		defer RecoverPanic("waitgroup task")
		panic("boom")
	})
	wg.Wait()
}

func TestSafeCall(t *testing.T) {
	t.Run("returns nil when fn succeeds", func(t *testing.T) {
		assert.NoError(t, SafeCall("task", func() error { return nil }))
	})

	t.Run("passes the error from fn through", func(t *testing.T) {
		errFn := errors.New("fn failed")
		assert.ErrorIs(t, SafeCall("task", func() error { return errFn }), errFn)
	})

	t.Run("turns a panic into an error naming the task", func(t *testing.T) {
		var err error
		require.NotPanics(t, func() {
			err = SafeCall("update", func() error {
				var m map[string]string
				m["key"] = "value"
				return nil
			})
		})
		assert.ErrorContains(t, err, "recovered from panic in update")
		assert.ErrorContains(t, err, "assignment to entry in nil map")
	})
}
