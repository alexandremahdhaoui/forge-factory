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

package synccontroller_test

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/alexandremahdhaoui/forge-factory/internal/controller/synccontroller"
	"github.com/stretchr/testify/require"
)

const lineOfAPerson = "\nreplace github.com/spf13/pflag => ../another\n"

func (w *mergedWorkspace) recordedDigestOfGoMod(t *testing.T) string {
	t.Helper()

	var record struct {
		Locks []struct {
			Path   string `json:"path"`
			SHA256 string `json:"sha256"`
		} `json:"locks"`
	}

	raw := w.read(t, filepath.Join(w.root, filepath.FromSlash(synccontroller.LockManifestPath)))
	require.NoError(t, json.Unmarshal([]byte(raw), &record))

	for _, lock := range record.Locks {
		if lock.Path == "golden-go/go.mod" {
			return lock.SHA256
		}
	}

	return ""
}

func (w *mergedWorkspace) digestOfGoMod(t *testing.T) string {
	t.Helper()

	return synccontroller.Digest([]byte(w.read(t, w.goMod())))
}

func TestASyncRecordsTheDigestOfAGoModThatOnlyTheFactoryChanged(t *testing.T) {
	t.Parallel()

	w := syncedMergedWorkspace(t)
	require.NotEqual(t, w.committed, w.read(t, w.goMod()))
	require.Equal(t, w.digestOfGoMod(t), w.recordedDigestOfGoMod(t))
}

func TestALockThatChangesItsOwnFileRecordsTheNewDigest(t *testing.T) {
	t.Parallel()

	w := syncedMergedWorkspace(t)
	afterSync := w.digestOfGoMod(t)
	w.tidyRaises("go.yaml.in/yaml/v4", "v4.0.0", "v4.0.1")

	require.NoError(t, w.lock(t))
	require.NotEqual(t, afterSync, w.digestOfGoMod(t))
	require.Equal(t, w.digestOfGoMod(t), w.recordedDigestOfGoMod(t))
}

func TestAChangeByAPersonNeverGetsADigestHoweverOftenTheFactoryRuns(t *testing.T) {
	t.Parallel()

	w := syncedMergedWorkspace(t)
	w.write(t, w.goMod(), w.read(t, w.goMod())+lineOfAPerson)

	for _, run := range []func(*testing.T) error{w.lock, w.lock, w.sync, w.lock} {
		require.NoError(t, run(t))
		require.Contains(t, w.read(t, w.goMod()), "../another")
		require.Empty(t, w.recordedDigestOfGoMod(t))
	}
}

func TestACommittedChangeByAPersonGetsADigestAgain(t *testing.T) {
	t.Parallel()

	w := syncedMergedWorkspace(t)
	w.write(t, w.goMod(), w.read(t, w.goMod())+lineOfAPerson)
	require.NoError(t, w.lock(t))
	require.Empty(t, w.recordedDigestOfGoMod(t))

	w.committed = w.read(t, w.goMod())
	require.NoError(t, w.lock(t))
	require.Equal(t, w.digestOfGoMod(t), w.recordedDigestOfGoMod(t))
}

func TestTheReportNamesTheFileThatAPersonChanged(t *testing.T) {
	t.Parallel()

	w := syncedMergedWorkspace(t)
	w.write(t, w.goMod(), w.read(t, w.goMod())+lineOfAPerson)

	report, err := w.c.Lock(t.Context(), parse(t, mergedFactory), w.root, "")
	require.NoError(t, err)
	require.Contains(t, report.Notes, "golden-go/go.mod holds a change that git does not hold and that "+
		"forge-factory did not write; commit it, or put the content of git back")
}
