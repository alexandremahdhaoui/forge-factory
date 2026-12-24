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

package addcontroller_test

import (
	"path/filepath"
	"testing"

	"github.com/alexandremahdhaoui/forge-factory/internal/adapter/fsadapter"
	"github.com/alexandremahdhaoui/forge-factory/internal/controller/addcontroller"
	"github.com/alexandremahdhaoui/forge-factory/internal/controller/clonecontroller"
	"github.com/alexandremahdhaoui/forge-factory/internal/controller/copiescontroller"
	"github.com/alexandremahdhaoui/forge-factory/internal/controller/speccontroller"
	"github.com/alexandremahdhaoui/forge-factory/internal/mocks/clonecontrollermock"
	"github.com/alexandremahdhaoui/forge-factory/internal/mocks/copiescontrollermock"
	"github.com/alexandremahdhaoui/forge-factory/internal/mocks/gitadaptermock"
	"github.com/alexandremahdhaoui/forge-factory/pkg/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

const factory = `version: "1"
name: golden
repos:
  - name: golden-factory
    url: git@github.com:x/golden-factory.git
  - name: golden-go
    url: git@github.com:x/golden-go.git
    languages: [go]
engines:
  - alias: go
    engine: forge://example.com/lang-go
`

var newRepo = config.Repo{Name: "golden-two", URL: "git@github.com:x/golden-two.git"}

type disk struct {
	root     string
	rootCopy string
	source   string
	git      *gitadaptermock.MockGit
}

func newDisk(t *testing.T) disk {
	t.Helper()

	root := t.TempDir()
	d := disk{
		root:     root,
		rootCopy: filepath.Join(root, "forge-factory.yaml"),
		source:   filepath.Join(root, "golden-factory", "workspace", "forge-factory.yaml"),
		git:      gitadaptermock.NewMockGit(t),
	}

	d.write(t, d.rootCopy, factory)
	d.write(t, d.source, factory)

	return d
}

func (d disk) write(t *testing.T, path, content string) {
	t.Helper()

	require.NoError(t, fsadapter.New().WriteFile(path, []byte(content)))
}

func (d disk) read(t *testing.T, path string) string {
	t.Helper()

	raw, err := fsadapter.New().ReadFile(path)
	require.NoError(t, err)

	return string(raw)
}

func (d disk) add(t *testing.T, repo config.Repo) (addcontroller.Report, error) {
	t.Helper()

	fs := fsadapter.New()

	return addcontroller.New(clonecontroller.New(fs, d.git), copiescontroller.New(fs)).
		Add(t.Context(), parse(t), d.rootCopy, d.root, repo)
}

func (d disk) requireNoEdit(t *testing.T) {
	t.Helper()

	require.Equal(t, factory, d.read(t, d.rootCopy))
	require.Equal(t, factory, d.read(t, d.source))
}

func parse(t *testing.T) config.Factory {
	t.Helper()

	f, err := config.Parse([]byte(factory))
	require.NoError(t, err)

	return f
}

func TestAddClonesTheRepositoryAndEditsTheSourceAndTheRootCopy(t *testing.T) {
	t.Parallel()

	d := newDisk(t)
	d.git.EXPECT().Clone(mock.Anything, newRepo.URL, filepath.Join(d.root, "golden-two")).Return(nil).Once()

	report, err := d.add(t, newRepo)
	require.NoError(t, err)

	assert.True(t, report.Cloned)
	assert.Equal(t, d.source, report.Copies.Source)
	assert.Equal(t, d.rootCopy, report.Copies.RootCopy)
	assert.Equal(t, 9, report.Edit.Line)
	assert.Contains(t, report.Edit.Now, "golden-two")
	assert.Contains(t, d.read(t, d.source), "golden-two")
	assert.Equal(t, d.read(t, d.source), d.read(t, d.rootCopy))
}

func TestAddEditsNoFileWhenTheCloneFails(t *testing.T) {
	t.Parallel()

	d := newDisk(t)
	d.git.EXPECT().Clone(mock.Anything, mock.Anything, mock.Anything).Return(assert.AnError).Once()

	_, err := d.add(t, newRepo)
	require.ErrorIs(t, err, assert.AnError)
	assert.Contains(t, err.Error(), "cloning golden-two")
	d.requireNoEdit(t)
}

func TestAddRefusesADeclaredNameBeforeItClones(t *testing.T) {
	t.Parallel()

	d := newDisk(t)

	_, err := d.add(t, config.Repo{Name: "golden-go", URL: newRepo.URL})
	require.ErrorIs(t, err, speccontroller.ErrExists)
	d.requireNoEdit(t)
}

func TestAddRefusesADeclaredURLBeforeItClones(t *testing.T) {
	t.Parallel()

	d := newDisk(t)

	_, err := d.add(t, config.Repo{Name: "golden-two", URL: "https://github.com/x/golden-go"})
	require.ErrorIs(t, err, speccontroller.ErrURLExists)
	d.requireNoEdit(t)
}

func TestAddClonesNothingWhenTheTwoCopiesDiffer(t *testing.T) {
	t.Parallel()

	d := newDisk(t)
	d.write(t, d.source, factory+"# an edit\n")

	_, err := d.add(t, newRepo)
	require.ErrorIs(t, err, copiescontroller.ErrCopiesDiffer)
	assert.Contains(t, err.Error(), `adding "golden-two"`)
	assert.Equal(t, factory, d.read(t, d.rootCopy))
}

func TestAddKeepsADirectoryThatIsAlreadyACloneOfTheRepository(t *testing.T) {
	t.Parallel()

	d := newDisk(t)
	dir := filepath.Join(d.root, "golden-two")
	d.write(t, filepath.Join(dir, ".git", "HEAD"), "")
	d.git.EXPECT().OriginURL(mock.Anything, dir).Return("https://github.com/x/golden-two", nil).Once()

	report, err := d.add(t, newRepo)
	require.NoError(t, err)
	assert.False(t, report.Cloned)
	assert.Contains(t, d.read(t, d.source), "golden-two")
}

func TestAddRefusesADirectoryWithADifferentOrigin(t *testing.T) {
	t.Parallel()

	d := newDisk(t)
	dir := filepath.Join(d.root, "golden-two")
	d.write(t, filepath.Join(dir, ".git", "HEAD"), "")
	d.git.EXPECT().OriginURL(mock.Anything, dir).Return("git@github.com:y/golden-two.git", nil).Once()

	_, err := d.add(t, newRepo)
	require.ErrorIs(t, err, clonecontroller.ErrOtherOrigin)
	d.requireNoEdit(t)
}

func TestAddRefusesADirectoryThatIsNoGitRepository(t *testing.T) {
	t.Parallel()

	d := newDisk(t)
	d.write(t, filepath.Join(d.root, "golden-two", ".envrc"), "")

	_, err := d.add(t, newRepo)
	require.ErrorIs(t, err, clonecontroller.ErrNotARepo)
	d.requireNoEdit(t)
}

func TestAddReportsAWriteThatFails(t *testing.T) {
	t.Parallel()

	copies := copiescontroller.Copies{Content: []byte(factory)}

	keeper := copiescontrollermock.NewMockKeeper(t)
	keeper.EXPECT().Read(mock.Anything, "/w/forge-factory.yaml", "/w").Return(copies, nil).Once()
	keeper.EXPECT().Write(copies, mock.Anything).Return(assert.AnError).Once()

	cloner := clonecontrollermock.NewMockCloner(t)
	cloner.EXPECT().Clone(mock.Anything, mock.Anything, "/w").Return(clonecontroller.Report{}, nil).Once()

	_, err := addcontroller.New(cloner, keeper).
		Add(t.Context(), parse(t), "/w/forge-factory.yaml", "/w", newRepo)
	require.ErrorIs(t, err, assert.AnError)
	assert.Contains(t, err.Error(), `adding "golden-two"`)
}
