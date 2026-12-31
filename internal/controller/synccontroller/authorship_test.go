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
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alexandremahdhaoui/forge-factory/internal/controller/synccontroller"
	"github.com/alexandremahdhaoui/forge-factory/pkg/config"
	"github.com/stretchr/testify/mock"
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
	require.Contains(t, report.Notes, "golden-go/go.mod holds a content that git does not hold and that "+
		"forge-factory did not write. Commit the file, or put the content of git back. "+
		"When git does not hold the file at all, delete it and run: forge-factory sync")
}

func TestAFileThatExistsAndThatGitDoesNotHoldGetsNoDigest(t *testing.T) {
	t.Parallel()

	w := newMergedWorkspace(t)
	w.committed = ""
	w.write(t, w.goMod(), memberGoModBeforeTheFactory+lineOfAPerson)

	for _, run := range []func(*testing.T) error{w.sync, w.lock, w.lock} {
		require.NoError(t, run(t))
		require.Contains(t, w.read(t, w.goMod()), "../another")
		require.Empty(t, w.recordedDigestOfGoMod(t))
	}
}

func TestADigestDoesNotOutliveTheCommitThatItWasRecordedOver(t *testing.T) {
	t.Parallel()

	w := syncedMergedWorkspace(t)
	beforeTheCommit := w.committed

	w.write(t, w.goMod(), w.read(t, w.goMod())+lineOfAPerson)
	w.committed = w.read(t, w.goMod())
	require.NoError(t, w.lock(t))
	require.NotEmpty(t, w.recordedDigestOfGoMod(t))

	w.committed = beforeTheCommit
	require.NoError(t, w.lock(t))
	require.Empty(t, w.recordedDigestOfGoMod(t), "git reset --soft took the commit away, and the line of the person is still there")
}

func TestATakenFileGetsNoDigestFromALock(t *testing.T) {
	t.Parallel()

	w := syncedMergedWorkspace(t)
	require.NotEmpty(t, w.recorded(t, "Cargo.toml").SHA256)

	w.write(t, filepath.Join(w.root, "Cargo.toml"), renderedCargoToml+"# a person\n")
	_, err := w.c.Take(w.root, "Cargo.toml")
	require.NoError(t, err)

	require.NoError(t, w.lock(t))
	require.Empty(t, w.recorded(t, "Cargo.toml").SHA256)

	require.NoError(t, w.sync(t))
	require.NotEmpty(t, w.recorded(t, "Cargo.toml").SHA256, "a sync writes the whole file, so nothing of the person is left")
}

func TestALockFileAtTheRootThatThePersonChangedIsNamedAndGetsNoDigest(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	h.repos.EXPECT().Identity(mock.Anything).Return(map[string]string{}, nil).Once()
	h.answers("forge://example.com/lang-go", "language", map[string]any{"language": "go"})
	h.answers("forge://example.com/lang-go", "render", map[string]any{"files": []any{}, "lockfiles": []string{"/w/Cargo.lock"}})
	h.fs.EXPECT().Exists("/w/Cargo.lock").Return(true, nil).Twice()
	h.fs.EXPECT().ReadFile("/w/Cargo.lock").Return([]byte("a version of a person\n"), nil).Twice()
	h.recordWrites()

	report, err := h.c.Lock(t.Context(), parse(t, factory), "/w", "")
	require.NoError(t, err)
	require.JSONEq(t, `{"version":1,"locks":[{"path":"Cargo.lock"}]}`, h.wrote["/w/.forge/dependency-locks.json"])
	require.Contains(t, strings.Join(report.Notes, "\n"), "Cargo.lock holds a content")
}

func TestTheRecordNamesEachMemberButNotTheRepositoryThatHoldsTheState(t *testing.T) {
	t.Parallel()

	f := parse(t, twoMemberFactory)
	require.Equal(t, []string{"golden-go", "other-go"}, synccontroller.MembersThatABuildReads(f))

	f.State = &config.State{Spec: map[string]any{"path": "./other-go"}}
	require.Equal(t, []string{"golden-go"}, synccontroller.MembersThatABuildReads(f))
}

func TestTheRecordNamesAllMembersAlsoAfterASyncOfOneMemberAndAfterATake(t *testing.T) {
	t.Parallel()

	const members = "\"members\": [\n    \"golden-go\",\n    \"golden-rust\"\n  ]"

	w := syncedMergedWorkspace(t)
	require.Contains(t, w.generatedRecord(t), members)

	_, err := w.c.Sync(t.Context(), parse(t, mergedFactory), w.root, "golden-go")
	require.NoError(t, err)
	require.Contains(t, w.generatedRecord(t), members)

	_, err = w.c.Take(w.root, "Cargo.toml")
	require.NoError(t, err)
	require.Contains(t, w.generatedRecord(t), members)
}

func (w *mergedWorkspace) generatedRecord(t *testing.T) string {
	t.Helper()

	return w.read(t, filepath.Join(w.root, filepath.FromSlash(synccontroller.GeneratedManifestPath)))
}

func theContentOfGit(w *mergedWorkspace, t *testing.T) {
	t.Helper()

	w.write(t, w.goMod(), w.committed)
}

func TestAPersonWhoPutsTheContentOfGitBackAsTheNoteSaysGetsTheDeclaredVersionsFromTheNextSync(t *testing.T) {
	t.Parallel()

	for _, inGit := range []string{"v1.5.0", "v1.6.1"} {
		t.Run("git holds "+inGit, func(t *testing.T) {
			t.Parallel()

			w := newMergedWorkspace(t)
			w.committed = strings.Replace(memberGoModBeforeTheFactory, "yaml v1.5.0", "yaml "+inGit, 1)
			theContentOfGit(w, t)
			require.NoError(t, w.sync(t))

			w.write(t, w.goMod(), w.read(t, w.goMod())+lineOfAPerson)
			report, err := w.c.Lock(t.Context(), parse(t, mergedFactory), w.root, "")
			require.NoError(t, err)
			require.Contains(t, strings.Join(report.Notes, "\n"), "put the content of git back")

			theContentOfGit(w, t)
			require.NoError(t, w.lock(t), "lock accepts the content of git too")
			require.NoError(t, w.sync(t))
			require.Contains(t, w.read(t, w.goMod()), "sigs.k8s.io/yaml v1.6.0")
			require.NotContains(t, w.read(t, w.goMod()), "../another")
			require.NoError(t, w.lock(t))
			require.Equal(t, w.digestOfGoMod(t), w.recordedDigestOfGoMod(t))
		})
	}
}

func TestAWholeFileWithTheContentOfGitGetsItsRenderAgain(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	h.committed = map[string]string{"/w/golden-go/settings.json": "old\n"}
	h.record = []byte(`{"version":1,"files":[{"path":"golden-go/settings.json","sha256":"` + synccontroller.Digest([]byte("last render\n")) + `"}]}`)
	h.envrcExists(t, true)
	h.repos.EXPECT().Identity(mock.Anything).Return(map[string]string{}, nil).Once()
	h.answers("forge://example.com/lang-go", "language", map[string]any{"language": "go"})
	h.answers("forge://example.com/lang-go", "render", map[string]any{
		"files": []map[string]any{{"path": "/w/golden-go/settings.json", "content": "new render\n"}},
	})
	h.fs.EXPECT().Exists("/w/golden-go/settings.json").Return(true, nil)
	h.fs.EXPECT().ReadFile("/w/golden-go/settings.json").Return([]byte("old\n"), nil)
	h.recordWrites()

	_, err := h.c.Sync(t.Context(), parse(t, factory), "/w", "")
	require.NoError(t, err)
	require.Equal(t, "new render\n", h.wrote["/w/golden-go/settings.json"])
}

func TestAnOlderVersionThatAPersonWroteIsNeverAReasonToLowerTheDeclaration(t *testing.T) {
	t.Parallel()

	w := syncedMergedWorkspace(t)
	w.write(t, w.goMod(), strings.Replace(w.read(t, w.goMod()), "yaml v1.6.0", "yaml v1.5.0", 1)+lineOfAPerson)

	err := w.sync(t)
	require.ErrorIs(t, err, synccontroller.ErrDiffersFromLastRender)
	require.ErrorContains(t, err, "the copy on disk requires v1.5.0, forge-factory.yaml declares v1.6.0")
	require.ErrorContains(t, err, "Put the declared version of each module above into golden-go/go.mod.")
	require.NotContains(t, err.Error(), "Raise the declaration")

	w.replaceInGoMod(t, "yaml v1.5.0", "yaml v1.6.0")
	require.NoError(t, w.sync(t))
	require.Contains(t, w.read(t, w.goMod()), "../another", "the line of the person stays")
}

const cargoTomlOfAPerson = renderedCargoToml + "# a person\n"

func loseTheRecord(t *testing.T, w *mergedWorkspace) {
	t.Helper()

	w.write(t, filepath.Join(w.root, filepath.FromSlash(synccontroller.GeneratedManifestPath)), `{"version":1,"files":[]}`)
}

func TestASyncOfOneMemberKeepsTheProtectionOfTheFilesOfAllOthers(t *testing.T) {
	t.Parallel()

	w := syncedMergedWorkspace(t)
	_, err := w.c.Sync(t.Context(), parse(t, mergedFactory), w.root, "golden-go")
	require.NoError(t, err)

	cargo := filepath.Join(w.root, "Cargo.toml")
	w.write(t, cargo, cargoTomlOfAPerson)

	require.ErrorIs(t, w.sync(t), synccontroller.ErrDiffersFromLastRender)
	require.Equal(t, cargoTomlOfAPerson, w.read(t, cargo))
}

func TestAChangedFileWithoutARecordIsRefusedByNameAlsoAfterALock(t *testing.T) {
	t.Parallel()

	w := syncedMergedWorkspace(t)
	cargo := filepath.Join(w.root, "Cargo.toml")
	w.write(t, cargo, cargoTomlOfAPerson)
	loseTheRecord(t, w)

	for _, before := range []func(*testing.T) error{func(*testing.T) error { return nil }, w.lock} {
		require.NoError(t, before(t))

		err := w.sync(t)
		require.ErrorIs(t, err, synccontroller.ErrNoRecordedDigest)
		require.ErrorContains(t, err, "mv Cargo.toml Cargo.toml.bak && forge-factory sync")
		require.Equal(t, cargoTomlOfAPerson, w.read(t, cargo))
	}

	require.NoError(t, os.Rename(cargo, cargo+".bak"))
	require.NoError(t, w.sync(t))
	require.Equal(t, renderedCargoToml, w.read(t, cargo))
	require.Equal(t, cargoTomlOfAPerson, w.read(t, cargo+".bak"))
}

func TestAFileWithoutARecordThatHoldsTheRenderIsRecordedAgain(t *testing.T) {
	t.Parallel()

	w := syncedMergedWorkspace(t)
	loseTheRecord(t, w)

	require.NoError(t, w.sync(t))
	require.NotEmpty(t, w.recorded(t, "Cargo.toml").SHA256)
}

func TestASyncReplacesAChangedFileThatTakeSavedEvenAfterAnotherBackup(t *testing.T) {
	t.Parallel()

	w := syncedMergedWorkspace(t)
	cargo := filepath.Join(w.root, "Cargo.toml")
	w.write(t, cargo+".bak", "an older change\n")
	w.write(t, cargo, cargoTomlOfAPerson)

	report, err := w.c.Take(w.root, "Cargo.toml")
	require.NoError(t, err)
	require.Equal(t, "Cargo.toml.bak.2", report.Backup)

	require.NoError(t, w.sync(t))
	require.Equal(t, renderedCargoToml, w.read(t, cargo))
	require.Equal(t, cargoTomlOfAPerson, w.read(t, cargo+".bak.2"))
}

func TestARefusedSyncWritesNoRenderAndItsCommandLeadsToASettledWorkspace(t *testing.T) {
	t.Parallel()

	w := newMergedWorkspace(t)
	goModBefore := w.read(t, w.goMod())
	cargo := filepath.Join(w.root, "Cargo.toml")
	goWork := filepath.Join(w.root, "go.work")
	w.write(t, goWork, "an older render\n")
	w.write(t, cargo, cargoTomlOfAPerson)

	record := recordDocument(t, synccontroller.RenderedFile{Path: "go.work", SHA256: synccontroller.Digest([]byte("an older render\n"))})
	w.write(t, filepath.Join(w.root, filepath.FromSlash(synccontroller.GeneratedManifestPath)), string(record))

	err := w.sync(t)
	require.ErrorIs(t, err, synccontroller.ErrNoRecordedDigest)
	require.Equal(t, "an older render\n", w.read(t, goWork))
	require.Equal(t, goModBefore, w.read(t, w.goMod()))

	require.ErrorContains(t, err, "mv Cargo.toml Cargo.toml.bak && forge-factory sync")
	require.NoError(t, os.Rename(cargo, cargo+".bak"))

	report, err := w.syncReport(t, "    sigs.k8s.io/yaml: v1.6.0\n")
	require.NoError(t, err)
	require.Equal(t, renderedCargoToml, w.read(t, cargo))
	require.Contains(t, strings.Join(report.Locked, "\n"), "tidy", "the go.mod changed in this run, so its go.sum is settled")
}

func TestAFileThatHoldsItsRenderIsAcceptedAlthoughTheRecordHoldsAnOlderDigest(t *testing.T) {
	t.Parallel()

	w := syncedMergedWorkspace(t)
	record := recordDocument(t, synccontroller.RenderedFile{Path: "Cargo.toml", SHA256: synccontroller.Digest([]byte("an older render\n"))})
	w.write(t, filepath.Join(w.root, filepath.FromSlash(synccontroller.GeneratedManifestPath)), string(record))

	require.NoError(t, w.sync(t))
	require.Equal(t, synccontroller.Digest([]byte(renderedCargoToml)), w.recorded(t, "Cargo.toml").SHA256)
}

func TestOneRefusalNamesEachFileWithoutADigestAndItsOneCommandIsEnough(t *testing.T) {
	t.Parallel()

	w := syncedMergedWorkspace(t)
	cargo := filepath.Join(w.root, "Cargo.toml")
	goWork := filepath.Join(w.root, "go.work")
	renderedGoWork := w.read(t, goWork)
	w.write(t, goWork, renderedGoWork+"\n")
	w.write(t, goWork+".bak", "an older backup\n")
	w.write(t, cargo, cargoTomlOfAPerson)
	loseTheRecord(t, w)

	err := w.sync(t)
	require.ErrorIs(t, err, synccontroller.ErrNoRecordedDigest)
	require.ErrorContains(t, err, "nothing says who wrote it: Cargo.toml, go.work\n")
	require.Equal(t, renderedGoWork+"\n", w.read(t, goWork))
	require.Equal(t, cargoTomlOfAPerson, w.read(t, cargo))

	require.ErrorContains(t, err, "In the directory "+w.root+
		" run: mv Cargo.toml Cargo.toml.bak && mv go.work go.work.bak.2 && forge-factory sync")
	require.NoError(t, os.Rename(cargo, cargo+".bak"))
	require.NoError(t, os.Rename(goWork, goWork+".bak.2"))
	require.NoError(t, w.sync(t))
	require.Equal(t, renderedCargoToml, w.read(t, cargo))
	require.Equal(t, renderedGoWork, w.read(t, goWork))
}
