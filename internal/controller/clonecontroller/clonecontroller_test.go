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

package clonecontroller_test

import (
	"testing"

	"github.com/alexandremahdhaoui/forge-factory/internal/controller/clonecontroller"
	"github.com/alexandremahdhaoui/forge-factory/internal/mocks/fsadaptermock"
	"github.com/alexandremahdhaoui/forge-factory/internal/mocks/gitadaptermock"
	"github.com/alexandremahdhaoui/forge-factory/pkg/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

const factory = `version: "1"
name: golden
repos:
  - name: golden-go
    url: git@github.com:x/golden-go.git
    languages: [go]
  - name: golden-rust
    url: git@github.com:x/golden-rust.git
    languages: [rust]
engines:
  - alias: go
    engine: forge://example.com/lang-go
  - alias: rust
    engine: forge://example.com/lang-rust
`

func parse(t *testing.T, raw string) config.Factory {
	t.Helper()

	f, err := config.Parse([]byte(raw))
	require.NoError(t, err)

	return f
}

func TestCloneFetchesWhatIsMissing(t *testing.T) {
	t.Parallel()

	fs := fsadaptermock.NewMockFS(t)
	fs.EXPECT().Exists("/w/golden-go").Return(false, nil).Once()
	fs.EXPECT().Exists("/w/golden-rust").Return(false, nil).Once()

	git := gitadaptermock.NewMockGit(t)
	git.EXPECT().Clone(mock.Anything, "git@github.com:x/golden-go.git", "/w/golden-go").
		Return(nil).Once()
	git.EXPECT().Clone(mock.Anything, "git@github.com:x/golden-rust.git", "/w/golden-rust").
		Return(nil).Once()

	report, err := clonecontroller.New(fs, git).Clone(t.Context(), parse(t, factory), "/w")
	require.NoError(t, err)
	assert.Equal(t, []string{"golden-go", "golden-rust"}, report.Cloned)
	assert.Empty(t, report.Present)
}

func TestCloneLeavesAMemberThatIsAlreadyThere(t *testing.T) {
	t.Parallel()

	fs := fsadaptermock.NewMockFS(t)
	fs.EXPECT().Exists("/w/golden-go").Return(true, nil).Once()
	fs.EXPECT().Exists("/w/golden-go/.git").Return(true, nil).Once()
	fs.EXPECT().Exists("/w/golden-rust").Return(false, nil).Once()

	git := gitadaptermock.NewMockGit(t)
	git.EXPECT().OriginURL(mock.Anything, "/w/golden-go").Return("https://github.com/x/golden-go", nil).Once()
	git.EXPECT().Clone(mock.Anything, mock.Anything, "/w/golden-rust").Return(nil).Once()

	report, err := clonecontroller.New(fs, git).Clone(t.Context(), parse(t, factory), "/w")
	require.NoError(t, err)
	assert.Equal(t, []string{"golden-rust"}, report.Cloned)
	assert.Equal(t, []string{"golden-go"}, report.Present,
		"a clone must never be the thing that discards local work")
}

func TestCloneStopsWhenGitFails(t *testing.T) {
	t.Parallel()

	fs := fsadaptermock.NewMockFS(t)
	fs.EXPECT().Exists(mock.Anything).Return(false, nil).Twice()

	git := gitadaptermock.NewMockGit(t)
	git.EXPECT().Clone(mock.Anything, mock.Anything, mock.Anything).Return(assert.AnError).Once()

	_, err := clonecontroller.New(fs, git).Clone(t.Context(), parse(t, factory), "/w")
	require.ErrorIs(t, err, assert.AnError)
	assert.Contains(t, err.Error(), "cloning golden-go")
}

func TestCloneNamesEveryDirectoryItRefusesAndClonesNothing(t *testing.T) {
	t.Parallel()

	fs := fsadaptermock.NewMockFS(t)
	fs.EXPECT().Exists("/w/golden-go").Return(true, nil).Once()
	fs.EXPECT().Exists("/w/golden-go/.git").Return(false, nil).Once()
	fs.EXPECT().Exists("/w/golden-rust").Return(true, nil).Once()
	fs.EXPECT().Exists("/w/golden-rust/.git").Return(true, nil).Once()

	git := gitadaptermock.NewMockGit(t)
	git.EXPECT().OriginURL(mock.Anything, "/w/golden-rust").Return("git@github.com:y/golden-rust.git", nil).Once()

	_, err := clonecontroller.New(fs, git).Clone(t.Context(), parse(t, factory), "/w")
	require.ErrorIs(t, err, clonecontroller.ErrNotARepo)
	require.ErrorIs(t, err, clonecontroller.ErrOtherOrigin)
	assert.Contains(t, err.Error(), "/w/golden-go. Move the directory away")
	assert.Contains(t, err.Error(), `"git@github.com:y/golden-rust.git"`)
	assert.Contains(t, err.Error(), `"git@github.com:x/golden-rust.git"`)
}

func TestCloneReportsEveryFailedInspectionOfAMember(t *testing.T) {
	t.Parallel()

	for _, failing := range []struct {
		action string
		expect func(fs *fsadaptermock.MockFS, git *gitadaptermock.MockGit)
	}{
		{"inspecting the directory of golden-go", func(fs *fsadaptermock.MockFS, _ *gitadaptermock.MockGit) {
			fs.EXPECT().Exists("/w/golden-go").Return(false, assert.AnError).Once()
		}},
		{"inspecting the directory of golden-go", func(fs *fsadaptermock.MockFS, _ *gitadaptermock.MockGit) {
			fs.EXPECT().Exists("/w/golden-go").Return(true, nil).Once()
			fs.EXPECT().Exists("/w/golden-go/.git").Return(false, assert.AnError).Once()
		}},
		{"comparing the origin of golden-go", func(fs *fsadaptermock.MockFS, git *gitadaptermock.MockGit) {
			fs.EXPECT().Exists("/w/golden-go").Return(true, nil).Once()
			fs.EXPECT().Exists("/w/golden-go/.git").Return(true, nil).Once()
			git.EXPECT().OriginURL(mock.Anything, "/w/golden-go").Return("", assert.AnError).Once()
		}},
	} {
		fs := fsadaptermock.NewMockFS(t)
		fs.EXPECT().Exists("/w/golden-rust").Return(false, nil).Once()

		git := gitadaptermock.NewMockGit(t)
		failing.expect(fs, git)

		_, err := clonecontroller.New(fs, git).Clone(t.Context(), parse(t, factory), "/w")
		require.ErrorIs(t, err, assert.AnError)
		assert.Contains(t, err.Error(), failing.action)
	}
}
