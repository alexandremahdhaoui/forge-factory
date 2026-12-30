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

package clidriver_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/alexandremahdhaoui/forge-factory/internal/controller/addcontroller"
	"github.com/alexandremahdhaoui/forge-factory/internal/controller/copiescontroller"
	"github.com/alexandremahdhaoui/forge-factory/internal/controller/speccontroller"
	"github.com/alexandremahdhaoui/forge-factory/internal/controller/synccontroller"
	"github.com/alexandremahdhaoui/forge-factory/internal/driver/clidriver"
	"github.com/alexandremahdhaoui/forge-factory/internal/types/docstypes"
	"github.com/alexandremahdhaoui/forge-factory/pkg/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"sigs.k8s.io/yaml"
)

var added = addcontroller.Report{
	Cloned: true,
	Copies: copiescontroller.Copies{
		Source:   "/w/golden-factory/workspace/forge-factory.yaml",
		RootCopy: "/w/forge-factory.yaml",
	},
	Edit: speccontroller.Edit{Line: 7, Now: "  - name: golden-two"},
}

func TestAddDeclaresTheMemberThenSyncsWithIt(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	h.reads(factory)

	root, err := os.Getwd()
	require.NoError(t, err)

	repo := config.Repo{Name: "golden-two", URL: "git@x:y.git", Languages: []string{"go"}}
	h.add.EXPECT().Add(mock.Anything, mock.Anything, "forge-factory.yaml", root, repo).Return(added, nil).Once()

	var synced config.Factory

	h.sync.EXPECT().Sync(mock.Anything, mock.Anything, root, mock.Anything).
		RunAndReturn(func(_ context.Context, f config.Factory, root, _ string) (synccontroller.Report, error) {
			synced = f

			return synccontroller.Report{Root: root}, nil
		}).Once()

	require.NoError(t, h.driver.Run(t.Context(), []string{"add", "golden-two", "git@x:y.git", "go"}))
	assert.Equal(t, repo, synced.Repos[len(synced.Repos)-1])
	assert.Contains(t, h.out.String(), "cloned git@x:y.git")
	assert.Contains(t, h.out.String(), "edited /w/golden-factory/workspace/forge-factory.yaml:7")
	assert.Contains(t, h.out.String(), "edited /w/forge-factory.yaml:7")
}

func TestAddTakesARepositoryWithoutALanguage(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	h.reads(factory)
	h.expectSync()
	h.add.EXPECT().Add(mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.MatchedBy(func(repo config.Repo) bool {
		return repo.Name == "golden-state" && len(repo.Languages) == 0
	})).Return(addcontroller.Report{}, nil).Once()

	require.NoError(t, h.driver.Run(t.Context(), []string{"add", "golden-state", "git@x:y.git"}))
	assert.Contains(t, h.out.String(), "kept the clone that was already there")
}

func TestAddWithoutAURLIsAUsageError(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	h.reads(factory)

	require.ErrorIs(t, h.driver.Run(t.Context(), []string{"add", "golden-two"}), clidriver.ErrUsage)
}

func TestAddThatIsRefusedNeverSyncs(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	h.reads(factory)
	h.add.EXPECT().Add(mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).
		Return(addcontroller.Report{}, copiescontroller.ErrCopiesDiffer).Once()

	err := h.driver.Run(t.Context(), []string{"add", "golden-two", "git@x:y.git"})
	require.ErrorIs(t, err, copiescontroller.ErrCopiesDiffer)
}

func TestAnAddReportThatCannotBePrintedIsAnError(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	h.reads(factory)
	h.add.EXPECT().Add(mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(added, nil).Once()

	driver := clidriver.New(brokenWriter{}, h.fs, h.clone, h.add, h.copies, h.sync, h.revise, h.state, nil, nil, nil, nil, func(int) {})

	require.ErrorIs(t, driver.Run(t.Context(), []string{"add", "golden-two", "git@x:y.git"}), assert.AnError)
}

func TestUsageShowsTheSameArgumentsForAddAsTheConceptsFile(t *testing.T) {
	t.Parallel()

	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "docs", "concepts.yaml"))
	require.NoError(t, err)

	var concepts docstypes.Concepts

	require.NoError(t, yaml.Unmarshal(raw, &concepts))

	for _, verb := range concepts.Verbs {
		if verb.Name == "add" {
			assert.Contains(t, clidriver.Usage(), "  add "+verb.Args+"\n")

			return
		}
	}

	t.Fatal("docs/concepts.yaml does not list the verb add")
}
