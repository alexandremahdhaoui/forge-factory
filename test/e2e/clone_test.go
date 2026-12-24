//go:build e2e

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

package e2e_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestADeclaredMemberIsRefusedBySyncUntilCloneFetchesIt(t *testing.T) {
	ws := newAddWorkspace(t)
	ws.declare(t, "sample-two", ws.remote(t, "sample-two", map[string]string{"README.md": "two\n"}))
	ws.declare(t, "sample-three", ws.remote(t, "sample-three", map[string]string{"README.md": "three\n"}))

	before := snapshot(t, ws.root)

	out, err := run(t, ws.root, "sync")
	require.Error(t, err, out)
	assert.Contains(t, out, "sample-two, sample-three")
	assert.Contains(t, out, "Run: forge-factory clone")
	assert.Equal(t, before, snapshot(t, ws.root))

	out = mustRun(t, ws.root, "clone")
	assert.Contains(t, out, "cloned sample-two")
	assert.Contains(t, out, "cloned sample-three")
	assert.Equal(t, "two\n", read(t, filepath.Join(ws.root, "sample-two", "README.md")))

	mustRun(t, ws.root, "sync")
}

func TestCloneRefusesADirectoryThatAnOldSyncLeftBehindAndDeletesNothing(t *testing.T) {
	ws := newAddWorkspace(t)
	ws.declare(t, "sample-two", ws.remote(t, "sample-two", map[string]string{"README.md": "two\n"}))
	ws.declare(t, "sample-three", ws.remote(t, "sample-three", map[string]string{"README.md": "three\n"}))

	leftover := filepath.Join(ws.root, "sample-two")
	require.NoError(t, os.Mkdir(leftover, 0o755))
	write(t, filepath.Join(leftover, ".envrc"), "export A=1\n")

	before := snapshot(t, ws.root)

	out, err := run(t, ws.root, "clone")
	require.Error(t, err, out)
	assert.Contains(t, out, "cloning sample-two")
	assert.Contains(t, out, leftover+". Move the directory away")
	assert.Equal(t, before, snapshot(t, ws.root))

	require.NoError(t, os.Rename(leftover, filepath.Join(t.TempDir(), "sample-two")))
	mustRun(t, ws.root, "clone")
	assert.Equal(t, "two\n", read(t, filepath.Join(leftover, "README.md")))
}

func TestCloneRefusesARepositoryWithAnotherOrigin(t *testing.T) {
	ws := newAddWorkspace(t)
	declared := ws.remote(t, "sample-two", map[string]string{"README.md": "two\n"})
	other := ws.remote(t, "other", map[string]string{"README.md": "other\n"})
	ws.declare(t, "sample-two", declared)
	git(t, ws.root, "clone", "--quiet", other, "sample-two")

	out, err := run(t, ws.root, "clone")
	require.Error(t, err, out)
	assert.Contains(t, out, other)
	assert.Contains(t, out, declared)
	assert.Equal(t, "other\n", read(t, filepath.Join(ws.root, "sample-two", "README.md")))
}
