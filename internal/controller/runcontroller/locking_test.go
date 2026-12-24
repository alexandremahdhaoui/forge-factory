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

package runcontroller

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// failLocker refuses every lock. A lock this controller cannot take means
// another process may be writing the same clone, so every caller must stop
// rather than proceed unserialized.
type failLocker struct{}

func (failLocker) Lock(string) (func(), error) {
	return nil, errors.New("the lock is held")
}

func (r *rig) withFailingLock() {
	r.c = New(r.fs, r.git, r.exec, r.sync, failLocker{}, r.out)
}

// A worktree registration lives inside the clone, so it is shared state
// between every process that names the same clone. Proceeding without the
// lock would let two of them register into one git directory at once.
func TestALockThatCannotBeTakenStopsTheWork(t *testing.T) {
	r := newRig(t)
	r.withFailingLock()

	err := r.c.worktreeAdd(context.Background(), t.TempDir(), "aaa", t.TempDir())
	require.ErrorContains(t, err, "the lock is held")
}

func TestWarmTupleIsBestEffort(t *testing.T) {
	// The warm marker is an optimisation. Failing to write it must never
	// fail the run it was meant to speed up, because the next run rebuilds
	// what the marker would have skipped.
	target := runnable{Name: "tool", Src: "./cmd/tool"}

	t.Run("an unwritable path", func(t *testing.T) {
		r := newRig(t)

		// A regular file where the marker's directory belongs, so MkdirAll
		// fails before anything is written.
		blocked := filepath.Join(t.TempDir(), "file")
		require.NoError(t, os.WriteFile(blocked, nil, 0o600))

		require.NotPanics(t, func() {
			r.c.writeWarmTuple(blocked, "some-key", "/repo", target)
		})
	})

	t.Run("a refusing filesystem", func(t *testing.T) {
		r := newRig(t)
		cache := t.TempDir()
		r.fs.writeErr[warmTuplePath(cache, "some-key")] = errors.New("read only")

		require.NotPanics(t, func() {
			r.c.writeWarmTuple(cache, "some-key", "/repo", target)
		})
	})
}
