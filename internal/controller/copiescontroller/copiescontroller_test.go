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

package copiescontroller_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/alexandremahdhaoui/forge-factory/internal/adapter/fsadapter"
	"github.com/alexandremahdhaoui/forge-factory/internal/controller/copiescontroller"
	"github.com/alexandremahdhaoui/forge-factory/internal/mocks/fsadaptermock"
	"github.com/alexandremahdhaoui/forge-factory/pkg/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

const content = "name: golden\n"

var factory = config.Factory{Repos: []config.Repo{{Name: "golden-factory"}, {Name: "golden-go"}}}

type disk struct {
	root     string
	rootCopy string
	source   string
	copies   *copiescontroller.Controller
}

func newDisk(t *testing.T) disk {
	t.Helper()

	root := t.TempDir()
	d := disk{
		root:     root,
		rootCopy: filepath.Join(root, "forge-factory.yaml"),
		source:   filepath.Join(root, "golden-factory", "workspace", "forge-factory.yaml"),
		copies:   copiescontroller.New(fsadapter.New()),
	}

	write(t, d.rootCopy, content)
	write(t, d.source, content)

	return d
}

func write(t *testing.T, path, content string) {
	t.Helper()

	require.NoError(t, fsadapter.New().WriteFile(path, []byte(content)))
}

func read(t *testing.T, path string) string {
	t.Helper()

	raw, err := os.ReadFile(path)
	require.NoError(t, err)

	return string(raw)
}

func TestAWriteReachesTheSourceAndTheRootCopy(t *testing.T) {
	t.Parallel()

	d := newDisk(t)

	copies, err := d.copies.Read(factory, d.rootCopy, d.root)
	require.NoError(t, err)
	assert.Equal(t, copiescontroller.Copies{Source: d.source, RootCopy: d.rootCopy, Content: []byte(content)}, copies)

	require.NoError(t, d.copies.Write(copies, []byte("name: next\n")))
	assert.Equal(t, "name: next\n", read(t, d.source))
	assert.Equal(t, "name: next\n", read(t, d.rootCopy))
}

func TestReadExplainsWhatToDoWhenNoMemberContainsTheSource(t *testing.T) {
	t.Parallel()

	d := newDisk(t)
	require.NoError(t, fsadapter.New().Remove(filepath.Join(d.root, "golden-factory")))

	_, err := d.copies.Read(factory, d.rootCopy, d.root)
	require.ErrorIs(t, err, copiescontroller.ErrNoSource)
	assert.Contains(t, err.Error(), "Run forge-factory clone")
}

func TestReadNamesEveryMemberThatContainsASource(t *testing.T) {
	t.Parallel()

	d := newDisk(t)
	write(t, filepath.Join(d.root, "golden-go", "workspace", "forge-factory.yaml"), content)

	_, err := d.copies.Read(factory, d.rootCopy, d.root)
	require.ErrorIs(t, err, copiescontroller.ErrManySources)
	assert.Contains(t, err.Error(), "golden-factory, golden-go")
}

func TestReadIgnoresASourceInADirectoryThatIsNoMember(t *testing.T) {
	t.Parallel()

	d := newDisk(t)
	write(t, filepath.Join(d.root, "stranger", "workspace", "forge-factory.yaml"), content)

	_, err := d.copies.Read(factory, d.rootCopy, d.root)
	require.NoError(t, err)
}

func TestReadNamesBothFilesWhenTheSourceAndTheRootCopyDiffer(t *testing.T) {
	t.Parallel()

	d := newDisk(t)
	write(t, d.source, content+"# an edit\n")

	_, err := d.copies.Read(factory, d.rootCopy, d.root)
	require.ErrorIs(t, err, copiescontroller.ErrCopiesDiffer)
	assert.Contains(t, err.Error(), d.source)
	assert.Contains(t, err.Error(), d.rootCopy)
}

func TestReadRefusesAPathThatIsNotTheRootCopy(t *testing.T) {
	t.Parallel()

	d := newDisk(t)

	_, err := d.copies.Read(factory, filepath.Join(d.root, "other.yaml"), d.root)
	require.ErrorIs(t, err, copiescontroller.ErrNotRootCopy)
	assert.Contains(t, err.Error(), "other.yaml")
	assert.Contains(t, err.Error(), d.rootCopy)
}

func TestReadAcceptsARelativePathToTheRootCopy(t *testing.T) {
	t.Parallel()

	d := newDisk(t)

	wd, err := os.Getwd()
	require.NoError(t, err)

	relative, err := filepath.Rel(wd, d.rootCopy)
	require.NoError(t, err)

	_, err = d.copies.Read(factory, relative, d.root)
	require.NoError(t, err)
}

func TestEveryDiskFailureIsReportedByItsAction(t *testing.T) {
	t.Parallel()

	const (
		rootCopy = "/w/forge-factory.yaml"
		source   = "/w/golden-factory/workspace/forge-factory.yaml"
	)

	calls := []struct {
		action string
		expect func(fs *fsadaptermock.MockFS, err error)
	}{
		{"looking for the source in golden-go", func(fs *fsadaptermock.MockFS, err error) {
			fs.EXPECT().Exists("/w/golden-go/workspace/forge-factory.yaml").Return(false, err).Once()
		}},
		{"reading the source", func(fs *fsadaptermock.MockFS, err error) {
			fs.EXPECT().ReadFile(source).Return([]byte(content), err).Once()
		}},
		{"reading the root copy", func(fs *fsadaptermock.MockFS, err error) {
			fs.EXPECT().ReadFile(rootCopy).Return([]byte(content), err).Once()
		}},
		{"writing the source", func(fs *fsadaptermock.MockFS, err error) {
			fs.EXPECT().WriteFile(source, mock.Anything).Return(err).Once()
		}},
		{"Copy " + source + " over " + rootCopy, func(fs *fsadaptermock.MockFS, err error) {
			fs.EXPECT().WriteFile(rootCopy, mock.Anything).Return(err).Once()
		}},
	}

	for failing, call := range calls {
		fs := fsadaptermock.NewMockFS(t)
		fs.EXPECT().Exists(source).Return(true, nil).Once()

		for i := range failing {
			calls[i].expect(fs, nil)
		}

		call.expect(fs, assert.AnError)

		controller := copiescontroller.New(fs)

		copies, err := controller.Read(factory, rootCopy, "/w")
		if err == nil {
			err = controller.Write(copies, []byte("name: next\n"))
		}

		require.ErrorIs(t, err, assert.AnError, call.action)
		assert.Contains(t, err.Error(), call.action)
	}
}
