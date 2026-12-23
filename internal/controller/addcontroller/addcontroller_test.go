package addcontroller_test

import (
	"path/filepath"
	"testing"

	"github.com/alexandremahdhaoui/forge-factory/internal/adapter/fsadapter"
	"github.com/alexandremahdhaoui/forge-factory/internal/controller/addcontroller"
	"github.com/alexandremahdhaoui/forge-factory/internal/controller/speccontroller"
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

	return addcontroller.New(fsadapter.New(), d.git).Add(t.Context(), parse(t), d.root, repo)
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
	assert.Equal(t, []addcontroller.Edit{{Path: d.source, Line: 9}, {Path: d.rootCopy, Line: 9}}, report.Edits)
	assert.Contains(t, report.Entry, "golden-two")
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

func TestAddExplainsWhatToDoWhenNoMemberContainsTheSource(t *testing.T) {
	t.Parallel()

	d := newDisk(t)
	require.NoError(t, fsadapter.New().Remove(filepath.Join(d.root, "golden-factory")))

	_, err := d.add(t, newRepo)
	require.ErrorIs(t, err, addcontroller.ErrNoSource)
	assert.Contains(t, err.Error(), "Run forge-factory clone")
	assert.Equal(t, factory, d.read(t, d.rootCopy))
}

func TestAddNamesEveryMemberThatContainsASource(t *testing.T) {
	t.Parallel()

	d := newDisk(t)
	d.write(t, filepath.Join(d.root, "golden-go", "workspace", "forge-factory.yaml"), factory)

	_, err := d.add(t, newRepo)
	require.ErrorIs(t, err, addcontroller.ErrManySources)
	assert.Contains(t, err.Error(), "golden-factory, golden-go")
	d.requireNoEdit(t)
}

func TestAddIgnoresASourceInADirectoryThatIsNoMember(t *testing.T) {
	t.Parallel()

	d := newDisk(t)
	d.write(t, filepath.Join(d.root, "stranger", "workspace", "forge-factory.yaml"), factory)
	d.git.EXPECT().Clone(mock.Anything, mock.Anything, mock.Anything).Return(nil).Once()

	_, err := d.add(t, newRepo)
	require.NoError(t, err)
}

func TestAddNamesBothFilesWhenTheSourceAndTheRootCopyDiffer(t *testing.T) {
	t.Parallel()

	d := newDisk(t)
	d.write(t, d.source, factory+"# an edit\n")

	_, err := d.add(t, newRepo)
	require.ErrorIs(t, err, addcontroller.ErrCopiesDiffer)
	assert.Contains(t, err.Error(), d.source)
	assert.Contains(t, err.Error(), d.rootCopy)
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
	require.ErrorIs(t, err, addcontroller.ErrOtherOrigin)
	assert.Contains(t, err.Error(), "git@github.com:y/golden-two.git")
	assert.Contains(t, err.Error(), newRepo.URL)
	d.requireNoEdit(t)
}

func TestAddRefusesADirectoryThatIsNoGitRepository(t *testing.T) {
	t.Parallel()

	d := newDisk(t)
	d.write(t, filepath.Join(d.root, "golden-two", ".envrc"), "")

	_, err := d.add(t, newRepo)
	require.ErrorIs(t, err, addcontroller.ErrNotARepo)
	d.requireNoEdit(t)
}

func TestAddReportsAnOriginThatCannotBeRead(t *testing.T) {
	t.Parallel()

	d := newDisk(t)
	d.write(t, filepath.Join(d.root, "golden-two", ".git", "HEAD"), "")
	d.git.EXPECT().OriginURL(mock.Anything, mock.Anything).Return("", assert.AnError).Once()

	_, err := d.add(t, newRepo)
	require.ErrorIs(t, err, assert.AnError)
	d.requireNoEdit(t)
}

func TestAddReportsEveryDiskFailureByItsAction(t *testing.T) {
	t.Parallel()

	const (
		root      = "/w"
		rootCopy  = "/w/forge-factory.yaml"
		source    = "/w/golden-factory/workspace/forge-factory.yaml"
		other     = "/w/golden-go/workspace/forge-factory.yaml"
		directory = "/w/golden-two"
	)

	calls := []struct {
		action string
		expect func(fs *fsadaptermock.MockFS, err error)
	}{
		{"looking for the source in golden-factory", func(fs *fsadaptermock.MockFS, err error) {
			fs.EXPECT().Exists(source).Return(true, err).Once()
		}},
		{"", func(fs *fsadaptermock.MockFS, err error) {
			fs.EXPECT().Exists(other).Return(false, err).Once()
		}},
		{"reading the source", func(fs *fsadaptermock.MockFS, err error) {
			fs.EXPECT().ReadFile(source).Return([]byte(factory), err).Once()
		}},
		{"reading the root copy", func(fs *fsadaptermock.MockFS, err error) {
			fs.EXPECT().ReadFile(rootCopy).Return([]byte(factory), err).Once()
		}},
		{"inspecting the directory of golden-two", func(fs *fsadaptermock.MockFS, err error) {
			fs.EXPECT().Exists(directory).Return(true, err).Once()
		}},
		{"inspecting the directory of golden-two", func(fs *fsadaptermock.MockFS, err error) {
			fs.EXPECT().Exists(directory+"/.git").Return(true, err).Once()
		}},
		{"to the source", func(fs *fsadaptermock.MockFS, err error) {
			fs.EXPECT().WriteFile(source, mock.Anything).Return(err).Once()
		}},
		{"Copy " + source + " over " + rootCopy, func(fs *fsadaptermock.MockFS, err error) {
			fs.EXPECT().WriteFile(rootCopy, mock.Anything).Return(err).Once()
		}},
	}

	for failing, call := range calls {
		if call.action == "" {
			continue
		}

		fs := fsadaptermock.NewMockFS(t)
		git := gitadaptermock.NewMockGit(t)
		git.EXPECT().OriginURL(mock.Anything, directory).Return(newRepo.URL, nil).Maybe()

		for i := range failing {
			calls[i].expect(fs, nil)
		}

		call.expect(fs, assert.AnError)

		_, err := addcontroller.New(fs, git).Add(t.Context(), parse(t), root, newRepo)
		require.ErrorIs(t, err, assert.AnError, call.action)
		assert.Contains(t, err.Error(), call.action)
	}
}
