// Copyright 2026 Alexandre Mahdhaoui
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

package lockadapter_test

import (
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/alexandremahdhaoui/forge-factory/internal/adapter/lockadapter"
)

// A second acquisition of the same key waits for the first release: that
// wait is the whole point - it is what turns two racing processes into a
// queue.
func TestASecondLockWaitsForTheFirstRelease(t *testing.T) {
	t.Parallel()

	key := filepath.Join(t.TempDir(), "git", "mirror")

	release, err := lockadapter.New().Lock(key)
	require.NoError(t, err)

	var entered atomic.Bool

	done := make(chan struct{})

	go func() {
		defer close(done)

		second, err := lockadapter.New().Lock(key)
		if err != nil {
			return
		}

		entered.Store(true)

		second()
	}()

	time.Sleep(50 * time.Millisecond)
	require.False(t, entered.Load(), "the second lock must wait while the first is held")

	release()

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the second lock never entered after the release")
	}

	require.True(t, entered.Load())
}

func TestDifferentKeysNeverWaitOnEachOther(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()

	releaseA, err := lockadapter.New().Lock(filepath.Join(dir, "a"))
	require.NoError(t, err)
	defer releaseA()

	releaseB, err := lockadapter.New().Lock(filepath.Join(dir, "b"))
	require.NoError(t, err)
	defer releaseB()
}
