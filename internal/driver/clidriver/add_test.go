package clidriver_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/alexandremahdhaoui/forge-factory/internal/controller/addcontroller"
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
	Edits: []addcontroller.Edit{
		{Path: "/w/golden-factory/workspace/forge-factory.yaml", Line: 7},
		{Path: "/w/forge-factory.yaml", Line: 7},
	},
	Entry: "  - name: golden-two",
}

func TestAddDeclaresTheMemberThenSyncsWithIt(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	h.reads(factory)

	root, err := os.Getwd()
	require.NoError(t, err)

	repo := config.Repo{Name: "golden-two", URL: "git@x:y.git", Languages: []string{"go"}}
	h.add.EXPECT().Add(mock.Anything, mock.Anything, root, repo).Return(added, nil).Once()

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
	h.add.EXPECT().Add(mock.Anything, mock.Anything, mock.Anything, mock.MatchedBy(func(repo config.Repo) bool {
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
	h.add.EXPECT().Add(mock.Anything, mock.Anything, mock.Anything, mock.Anything).
		Return(addcontroller.Report{}, addcontroller.ErrCopiesDiffer).Once()

	err := h.driver.Run(t.Context(), []string{"add", "golden-two", "git@x:y.git"})
	require.ErrorIs(t, err, addcontroller.ErrCopiesDiffer)
}

func TestAddRefusesAConfigFlagThatDoesNotNameTheRootCopy(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	h.fs.EXPECT().ReadFile("other.yaml").Return([]byte(factory), nil).Once()

	err := h.driver.Run(t.Context(), []string{"add", "--config", "other.yaml", "golden-two", "git@x:y.git"})
	require.ErrorIs(t, err, clidriver.ErrNotRootCopy)
	assert.Contains(t, err.Error(), "other.yaml")
}

func TestAnAddReportThatCannotBePrintedIsAnError(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	h.reads(factory)
	h.add.EXPECT().Add(mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(added, nil).Once()

	driver := clidriver.New(brokenWriter{}, h.fs, h.clone, h.add, h.sync, h.revise, h.state, nil, nil, nil, func(int) {})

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
