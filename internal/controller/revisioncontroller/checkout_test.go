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

package revisioncontroller_test

import (
	"context"
	"encoding/json"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alexandremahdhaoui/forge-factory/internal/adapter/execadapter"
	"github.com/alexandremahdhaoui/forge-factory/internal/adapter/fsadapter"
	"github.com/alexandremahdhaoui/forge-factory/internal/adapter/gitadapter"
	"github.com/alexandremahdhaoui/forge-factory/internal/controller/revisioncontroller"
	"github.com/alexandremahdhaoui/forge-factory/internal/controller/synccontroller"
	"github.com/alexandremahdhaoui/forge-factory/internal/mocks/engineadaptermock"
	"github.com/alexandremahdhaoui/forge-factory/internal/mocks/fsadaptermock"
	"github.com/alexandremahdhaoui/forge-factory/internal/mocks/gitadaptermock"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

const lockRecord = "/w/.forge/dependency-locks.json"

func fsWithoutALockRecord(t *testing.T) *fsadaptermock.MockFS {
	t.Helper()

	files := fsadaptermock.NewMockFS(t)
	for _, absent := range []string{
		lockRecord, "/w/.forge/factory-generated.json", "/w/forge-ci.yaml", "/w/forge-factory.yaml",
		"/w/golden-go/go.sum", "/w/golden-rust/Cargo.lock",
	} {
		files.EXPECT().Exists(absent).Return(false, nil).Maybe()
	}

	files.EXPECT().ReadFile(lockRecord).Return(nil, fs.ErrNotExist).Maybe()
	files.EXPECT().MkdirAll("/w/.forge").Return(nil).Maybe()
	files.EXPECT().WriteFile(lockRecord, mock.Anything).Return(nil).Maybe()

	return files
}

func gitThatHoldsNoFile(t *testing.T) *gitadaptermock.MockGit {
	t.Helper()

	git := gitadaptermock.NewMockGit(t)
	git.EXPECT().Show(mock.Anything, mock.Anything, "HEAD", mock.Anything).Return("", false, nil).Maybe()

	return git
}

func gitWithoutTheWorkOfAPerson(t *testing.T) *gitadaptermock.MockGit {
	t.Helper()

	git := gitThatHoldsNoFile(t)
	git.EXPECT().ChangedFiles(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
	git.EXPECT().StagedFiles(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
	git.EXPECT().AddedFiles(mock.Anything, mock.Anything, mock.Anything).Return(nil, nil).Maybe()
	git.EXPECT().CommitOnNoBranch(mock.Anything, mock.Anything).Return("", nil).Maybe()
	git.EXPECT().HoldsCommit(mock.Anything, mock.Anything, mock.Anything).Return(true, nil).Maybe()

	return git
}

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()

	res, err := execadapter.New().Run(t.Context(), dir, "git",
		append([]string{"-c", "user.name=t", "-c", "user.email=t@t"}, args...)...)
	require.NoError(t, err)
	require.Zero(t, res.ExitCode, res.Stderr)

	return res.Stdout
}

func write(t *testing.T, content string, path ...string) {
	t.Helper()

	target := filepath.Join(path...)
	require.NoError(t, os.MkdirAll(filepath.Dir(target), 0o750))
	require.NoError(t, os.WriteFile(target, []byte(content), 0o600))
}

func contentOf(t *testing.T, path ...string) string {
	t.Helper()

	content, err := os.ReadFile(filepath.Join(path...))
	require.NoError(t, err)

	return string(content)
}

func memberWithTwoCommits(t *testing.T, root, name string, files ...string) (first string) {
	t.Helper()

	member := filepath.Join(root, name)
	require.NoError(t, os.Mkdir(member, 0o750))
	git(t, member, "init", "-q", "-b", "main")

	for _, content := range []string{"first\n", "second\n"} {
		for _, file := range files {
			write(t, content, member, file)
			git(t, member, "add", file)
		}

		git(t, member, "commit", "-q", "-m", content)
	}

	return git(t, member, "rev-parse", "HEAD~1")[:40]
}

func checkoutOf(t *testing.T, root string, repos map[string]string) (revisioncontroller.Result, error) {
	t.Helper()

	caller := engineadaptermock.NewMockCaller(t)
	answers(t, caller, found(repos, nil))

	return revisioncontroller.New(caller, fsadapter.New(), gitadapter.New(execadapter.New())).
		Checkout(t.Context(), parse(t, factory), root, "abc123")
}

func recordTheLock(t *testing.T, root, file, content, inGit string) {
	t.Helper()

	entry := synccontroller.RenderedFile{SHA256: synccontroller.Digest([]byte(content))}
	if inGit != "" {
		entry.GitSHA256 = synccontroller.Digest([]byte(inGit))
	}

	_, err := synccontroller.WriteLocks(fsadapter.New(), root, synccontroller.Record{file: entry})
	require.NoError(t, err)
}

func TestCheckoutPutsItsOwnChangeOfAFileAwayBeforeItChangesTheCommit(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	first := memberWithTwoCommits(t, root, "golden-go", "go.mod")

	const written = "second, and a version that the factory wrote\n"

	write(t, written, root, "golden-go", "go.mod")
	recordTheLock(t, root, "golden-go/go.mod", written, "second\n")

	_, err := checkoutOf(t, root, map[string]string{"golden-go": first})
	require.NoError(t, err)
	require.Equal(t, "first\n", contentOf(t, root, "golden-go", "go.mod"))
}

func TestCheckoutNamesEachFileOfAPersonAndChangesNothing(t *testing.T) {
	t.Parallel()

	const line = "a line of a person\n"

	for file, ignored := range map[string]bool{"golden-rust/Cargo.toml": false, "golden-rust/ignored.lock": true, "Cargo.lock": false} {
		t.Run(file, func(t *testing.T) {
			t.Parallel()

			root := t.TempDir()
			firstGo := memberWithTwoCommits(t, root, "golden-go", "go.mod")
			firstRust := memberWithTwoCommits(t, root, "golden-rust", "Cargo.toml")

			if ignored {
				write(t, "ignored.lock\n", root, "golden-rust", ".git", "info", "exclude")
			}

			write(t, line, root, file)
			recordTheLock(t, root, file, "what the factory wrote\n", "")

			_, err := checkoutOf(t, root, map[string]string{"golden-go": firstGo, "golden-rust": firstRust})
			require.ErrorIs(t, err, revisioncontroller.ErrWorkOfAPerson)
			require.ErrorContains(t, err, "\n  "+file+"\n")
			require.Equal(t, line, contentOf(t, root, file))
			require.Equal(t, "second\n", contentOf(t, root, "golden-go", "go.mod"), "the member before it keeps its commit too")
		})
	}
}

func TestCheckoutTakesTheFilesAtTheRootFromTheCommitOfTheFactoryRepository(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	first := memberWithTwoCommits(t, root, "golden-go", "workspace/forge-ci.yaml", "workspace/forge-factory.yaml")
	write(t, "second\n", root, "forge-ci.yaml")
	write(t, "second\n", root, "forge-factory.yaml")

	result, err := checkoutOf(t, root, map[string]string{"golden-go": first})
	require.NoError(t, err)
	require.Equal(t, []string{"forge-ci.yaml", "forge-factory.yaml"}, result.Copies)
	require.Equal(t, "first\n", contentOf(t, root, "forge-ci.yaml"))
	require.Equal(t, "first\n", contentOf(t, root, "forge-factory.yaml"))
}

func TestCheckoutNamesAFileAtTheRootThatDiffersFromTheFactoryRepository(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	first := memberWithTwoCommits(t, root, "golden-go", "workspace/forge-ci.yaml")
	write(t, "second, and a line of a person\n", root, "forge-ci.yaml")

	_, err := checkoutOf(t, root, map[string]string{"golden-go": first})
	require.ErrorIs(t, err, revisioncontroller.ErrWorkOfAPerson)
	require.ErrorContains(t, err, "\n  forge-ci.yaml\n")
	require.Equal(t, "second, and a line of a person\n", contentOf(t, root, "forge-ci.yaml"))
	require.Equal(t, "second\n", contentOf(t, root, "golden-go", "workspace", "forge-ci.yaml"))
}

func restore(t *testing.T, root, content string) error {
	t.Helper()

	return restoreWithOrigin(t, root, content, map[string]string{
		"sha256": synccontroller.Digest([]byte(content)), "gitSha256": synccontroller.Digest([]byte("second\n")),
	})
}

func restoreWithOrigin(t *testing.T, root, content string, origin map[string]string) error {
	t.Helper()

	record := map[string]string{"revision": "abc123", "path": "golden-go/go.mod", "lockfile": content}
	maps.Copy(record, origin)

	payload, err := json.Marshal(record)
	require.NoError(t, err)

	caller := engineadaptermock.NewMockCaller(t)
	lists(t, caller, "golden-go/go.mod")
	answers(t, caller, map[string]any{"found": true, "payload": string(payload)})

	_, err = revisioncontroller.New(caller, fsadapter.New(), gitadapter.New(execadapter.New())).
		RestoreLocks(t.Context(), parse(t, factory), root, "abc123")

	return err
}

func TestTheRestoredLockFilesAreRecordedAsFilesOfTheFactory(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	memberWithTwoCommits(t, root, "golden-go", "go.mod")
	require.NoError(t, restore(t, root, "the tested version\n"))

	recorded, err := synccontroller.ReadLocks(fsadapter.New(), root)
	require.NoError(t, err)
	require.Equal(t, synccontroller.Record{"golden-go/go.mod": {
		Path:      "golden-go/go.mod",
		SHA256:    synccontroller.Digest([]byte("the tested version\n")),
		GitSHA256: synccontroller.Digest([]byte("second\n")),
	}}, recorded)
}

func TestARestoreNeverWritesOverTheLineOfAPerson(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	memberWithTwoCommits(t, root, "golden-go", "go.mod")
	write(t, "a line of a person\n", root, "golden-go", "go.mod")

	err := restore(t, root, "the tested version\n")
	require.ErrorIs(t, err, revisioncontroller.ErrWorkOfAPerson)
	require.ErrorContains(t, err, "golden-go/go.mod")
	require.Equal(t, "a line of a person\n", contentOf(t, root, "golden-go", "go.mod"))
}

func twoMembers(t *testing.T) (root string, revision map[string]string) {
	t.Helper()

	root = t.TempDir()

	return root, map[string]string{
		"golden-go":   memberWithTwoCommits(t, root, "golden-go", "go.mod"),
		"golden-rust": memberWithTwoCommits(t, root, "golden-rust", "Cargo.toml"),
	}
}

func requireThatNoMemberMoved(t *testing.T, root string) {
	t.Helper()

	require.Equal(t, "second\n", contentOf(t, root, "golden-go", "go.mod"), "the member before it keeps its commit too")
	require.Equal(t, "main\n", git(t, filepath.Join(root, "golden-go"), "branch", "--show-current"))
}

func TestCheckoutNamesAFileOfALaterMemberThatNoRecordHoldsAndMovesNoMember(t *testing.T) {
	t.Parallel()

	for _, file := range []string{"golden-rust/Cargo.toml", "golden-rust/a directory/a new file.md"} {
		t.Run(file, func(t *testing.T) {
			t.Parallel()

			root, revision := twoMembers(t)
			write(t, "a line of a person\n", root, file)

			_, err := checkoutOf(t, root, revision)
			require.ErrorIs(t, err, revisioncontroller.ErrWorkOfAPerson)
			require.ErrorContains(t, err, "\n  "+file+"\n")
			requireThatNoMemberMoved(t, root)
			require.Equal(t, "a line of a person\n", contentOf(t, root, file))
		})
	}
}

func TestCheckoutNamesACommitThatNoBranchHoldsAndMovesNoMember(t *testing.T) {
	t.Parallel()

	root, revision := twoMembers(t)
	rust := filepath.Join(root, "golden-rust")

	git(t, rust, "switch", "-q", "--detach")
	git(t, rust, "commit", "-q", "--allow-empty", "-m", "the work of a person")
	commit := git(t, rust, "rev-parse", "HEAD")[:40]

	_, err := checkoutOf(t, root, revision)
	require.ErrorIs(t, err, revisioncontroller.ErrWorkOfAPerson)
	require.ErrorContains(t, err, "\n  golden-rust "+commit+"\n")
	require.ErrorContains(t, err, "git switch -c")
	requireThatNoMemberMoved(t, root)

	git(t, rust, "switch", "-q", "-c", "kept")

	_, err = checkoutOf(t, root, revision)
	require.NoError(t, err)
	require.Equal(t, "first\n", contentOf(t, root, "golden-rust", "Cargo.toml"))
}

func TestCheckoutNamesACommitOfTheRevisionThatGitDoesNotHoldAndMovesNoMember(t *testing.T) {
	t.Parallel()

	const lost = "0123456789012345678901234567890123456789"

	root, revision := twoMembers(t)
	revision["golden-rust"] = lost

	_, err := checkoutOf(t, root, revision)
	require.ErrorIs(t, err, revisioncontroller.ErrNoCommit)
	require.ErrorContains(t, err, "\n  golden-rust "+lost+"\n")
	require.ErrorContains(t, err, "git fetch origin")
	requireThatNoMemberMoved(t, root)
}

func TestCheckoutMovesAMemberWhoseGeneratedFileSomebodyDeleted(t *testing.T) {
	t.Parallel()

	root, revision := twoMembers(t)
	recordTheLock(t, root, "golden-go/go.mod", "second\n", "second\n")
	require.NoError(t, os.Remove(filepath.Join(root, "golden-go", "go.mod")))

	_, err := checkoutOf(t, root, revision)
	require.NoError(t, err)
	require.Equal(t, "first\n", contentOf(t, root, "golden-go", "go.mod"))
}

func TestALockFileOfUnknownOriginStaysUnknownInEachClone(t *testing.T) {
	t.Parallel()

	const line = "a version, and a replace line of a person\n"

	for name, origin := range map[string]map[string]string{
		"nobody knows who wrote it":                         {},
		"the factory wrote it over a content that git lost": {"sha256": synccontroller.Digest([]byte(line)), "gitSha256": synccontroller.Digest([]byte("lost"))},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			root := t.TempDir()
			memberWithTwoCommits(t, root, "golden-go", "go.mod")
			require.NoError(t, restoreWithOrigin(t, root, line, origin))
			require.Equal(t, line, contentOf(t, root, "golden-go", "go.mod"))

			recorded, err := synccontroller.ReadLocks(fsadapter.New(), root)
			require.NoError(t, err)

			known, err := synccontroller.OriginIsKnown(t.Context(), fsadapter.New(), gitadapter.New(execadapter.New()), root,
				"golden-go/go.mod", recorded["golden-go/go.mod"])
			require.NoError(t, err)
			require.False(t, known)
		})
	}
}

func TestCheckoutNamesAFileOfTheFactoryThatSomebodyStagedAndMovesNoMember(t *testing.T) {
	t.Parallel()

	const written = "a version that the factory wrote\n"

	for file, inGit := range map[string]string{"Cargo.toml": "second\n", "Cargo.lock": ""} {
		t.Run(file, func(t *testing.T) {
			t.Parallel()

			root, revision := twoMembers(t)
			rust := filepath.Join(root, "golden-rust")

			write(t, written, rust, file)
			recordTheLock(t, root, "golden-rust/"+file, written, inGit)
			git(t, rust, "add", file)

			_, err := checkoutOf(t, root, revision)
			require.ErrorIs(t, err, revisioncontroller.ErrWorkOfAPerson)
			require.ErrorContains(t, err, "\n  golden-rust/"+file+"\n")
			require.ErrorContains(t, err, "git restore --staged")
			requireThatNoMemberMoved(t, root)
			require.Equal(t, written, contentOf(t, rust, file))
			require.Equal(t, file+"\n", git(t, rust, "diff", "--cached", "--name-only"))
		})
	}
}

func commitThatHolds(t *testing.T, member, file, content string) string {
	t.Helper()

	git(t, member, "switch", "-q", "-c", "holds-the-file")
	write(t, content, member, file)
	git(t, member, "add", file)
	git(t, member, "commit", "-q", "-m", "a commit with the file")
	commit := git(t, member, "rev-parse", "HEAD")[:40]
	git(t, member, "switch", "-q", "main")

	return commit
}

func TestCheckoutNamesAnIgnoredFileThatTheRevisionWouldReplaceAndMovesNoMember(t *testing.T) {
	t.Parallel()

	for inTheRevision, onDisk := range map[string]string{".envrc": ".envrc", "tools/lint/config": "tools"} {
		t.Run(inTheRevision, func(t *testing.T) {
			t.Parallel()

			root, revision := twoMembers(t)
			rust := filepath.Join(root, "golden-rust")
			revision["golden-rust"] = commitThatHolds(t, rust, inTheRevision, "the content of the revision\n")

			write(t, "/"+onDisk+"\n", rust, ".git", "info", "exclude")
			write(t, "a line of a person\n", rust, onDisk)
			require.Empty(t, git(t, rust, "status", "--porcelain"))

			_, err := checkoutOf(t, root, revision)
			require.ErrorIs(t, err, revisioncontroller.ErrWorkOfAPerson)
			require.ErrorContains(t, err, "\n  golden-rust/"+onDisk+"\n")
			requireThatNoMemberMoved(t, root)
			require.Equal(t, "a line of a person\n", contentOf(t, rust, onDisk))
		})
	}
}

func TestCheckoutReplacesAnIgnoredFileThatTheFactoryWrote(t *testing.T) {
	t.Parallel()

	const written = "what the factory wrote\n"

	root, revision := twoMembers(t)
	rust := filepath.Join(root, "golden-rust")
	revision["golden-rust"] = commitThatHolds(t, rust, ".envrc", "the content of the revision\n")

	write(t, "/.envrc\n", rust, ".git", "info", "exclude")
	write(t, written, rust, ".envrc")
	recordTheLock(t, root, "golden-rust/.envrc", written, "")

	_, err := checkoutOf(t, root, revision)
	require.NoError(t, err)
	require.Equal(t, "the content of the revision\n", contentOf(t, rust, ".envrc"))
}

func TestCheckoutMovesAMemberWhoseRevisionHoldsADirectoryInPlaceOfAFileOfGit(t *testing.T) {
	t.Parallel()

	root, revision := twoMembers(t)
	rust := filepath.Join(root, "golden-rust")
	later := commitThatHolds(t, rust, "tools/config", "the content of the revision\n")

	git(t, rust, "switch", "-q", "-c", "holds-a-file", "main")
	write(t, "a file of git\n", rust, "tools")
	git(t, rust, "add", "tools")
	git(t, rust, "commit", "-q", "-m", "a file in place of the directory")

	revision["golden-rust"] = later

	_, err := checkoutOf(t, root, revision)
	require.NoError(t, err)
	require.Equal(t, "the content of the revision\n", contentOf(t, rust, "tools", "config"))
}

func TestACheckoutThatStoppedBeforeTheFilesAtTheRootCompletesWhenItStartsAgain(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	first := memberWithTwoCommits(t, root, "golden-go", "workspace/forge-ci.yaml")
	write(t, "second\n", root, "forge-ci.yaml")
	git(t, filepath.Join(root, "golden-go"), "switch", "-q", "--detach", first)

	_, err := checkoutOf(t, root, map[string]string{"golden-go": first})
	require.NoError(t, err)
	require.Equal(t, "first\n", contentOf(t, root, "forge-ci.yaml"))
}

func TestCheckoutNamesAFileAtTheRootThatTheRevisionDoesNotHoldAndMovesNoMember(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	first := memberWithTwoCommits(t, root, "golden-go", "go.mod")
	member := filepath.Join(root, "golden-go")

	write(t, "the pipeline\n", member, "workspace", "forge-ci.yaml")
	git(t, member, "add", "workspace")
	git(t, member, "commit", "-q", "-m", "a pipeline")
	write(t, "the pipeline\n", root, "forge-ci.yaml")

	refused := func() {
		_, err := checkoutOf(t, root, map[string]string{"golden-go": first})
		require.ErrorIs(t, err, revisioncontroller.ErrNoSource)
		require.ErrorContains(t, err, "\n  forge-ci.yaml\n")
		require.Equal(t, "the pipeline\n", contentOf(t, root, "forge-ci.yaml"))
	}

	refused()
	requireThatNoMemberMoved(t, root)

	git(t, member, "switch", "-q", "--detach", first)
	refused()
}

func TestCheckoutKeepsAFileAtTheRootWhoseSourceNoCommitEverHeld(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	first := memberWithTwoCommits(t, root, "golden-go", "go.mod")
	write(t, "a pipeline without a factory repository\n", root, "forge-ci.yaml")

	result, err := checkoutOf(t, root, map[string]string{"golden-go": first})
	require.NoError(t, err)
	require.Empty(t, result.Copies)
	require.Equal(t, "a pipeline without a factory repository\n", contentOf(t, root, "forge-ci.yaml"))
}

func TestCheckoutNamesAnIgnoredDirectoryAndASymbolicLinkInTheWayAndMovesNoMember(t *testing.T) {
	t.Parallel()

	for name, one := range map[string]struct {
		inTheRevision string
		named         string
		place         func(t *testing.T, member string)
	}{
		"an ignored directory": {
			inTheRevision: "tools", named: "tools/a line of a person",
			place: func(t *testing.T, member string) { write(t, "a line\n", member, "tools", "a line of a person") },
		},
		"a symbolic link to a directory": {
			inTheRevision: "tools/config", named: "tools",
			place: func(t *testing.T, member string) {
				require.NoError(t, os.Symlink(t.TempDir(), filepath.Join(member, "tools")))
			},
		},
		"a symbolic link to nothing": {
			inTheRevision: "tools", named: "tools",
			place: func(t *testing.T, member string) {
				require.NoError(t, os.Symlink("/nowhere", filepath.Join(member, "tools")))
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			root, revision := twoMembers(t)
			rust := filepath.Join(root, "golden-rust")
			revision["golden-rust"] = commitThatHolds(t, rust, one.inTheRevision, "the content of the revision\n")

			write(t, "/tools\n", rust, ".git", "info", "exclude")
			one.place(t, rust)
			require.Empty(t, git(t, rust, "status", "--porcelain"))

			_, err := checkoutOf(t, root, revision)
			require.ErrorIs(t, err, revisioncontroller.ErrWorkOfAPerson)
			require.ErrorContains(t, err, "\n  golden-rust/"+one.named+"\n")
			requireThatNoMemberMoved(t, root)
		})
	}
}

func TestCheckoutMovesAMemberWhoseRevisionHoldsAFileInPlaceOfADirectoryOfGit(t *testing.T) {
	t.Parallel()

	root, revision := twoMembers(t)
	rust := filepath.Join(root, "golden-rust")
	revision["golden-rust"] = commitThatHolds(t, rust, "tools", "the content of the revision\n")

	write(t, "a file of git\n", rust, "tools", "config")
	git(t, rust, "add", "tools")
	git(t, rust, "commit", "-q", "-m", "a directory in place of the file")

	_, err := checkoutOf(t, root, revision)
	require.NoError(t, err)
	require.Equal(t, "the content of the revision\n", contentOf(t, rust, "tools"))
}

type gitThatBreaksAt struct {
	execadapter.Runner
	question string
}

func (g gitThatBreaksAt) Run(ctx context.Context, dir, name string, args ...string) (execadapter.Result, error) {
	if strings.Contains(strings.Join(args, " "), g.question) {
		return execadapter.Result{ExitCode: 1, Stderr: "git broke"}, nil
	}

	return g.Runner.Run(ctx, dir, name, args...)
}

func TestCheckoutMovesNoMemberWhenGitCannotAnswerAQuestion(t *testing.T) {
	t.Parallel()

	for _, question := range []string{
		"rev-parse --git-dir", "status --porcelain -z", "diff --cached", "--diff-filter=A", "for-each-ref", "ls-files --others",
		"log --all --max-count=1 --format=%H -- ", "hash-object", "--find-object=", "show HEAD:workspace/forge-ci.yaml",
	} {
		t.Run(question, func(t *testing.T) {
			t.Parallel()

			root := t.TempDir()
			revision := map[string]string{
				"golden-go":   memberWithTwoCommits(t, root, "golden-go", "go.mod", "workspace/forge-ci.yaml"),
				"golden-rust": memberWithTwoCommits(t, root, "golden-rust", "Cargo.toml"),
			}
			rust := filepath.Join(root, "golden-rust")
			revision["golden-rust"] = commitThatHolds(t, rust, "tools", "the content of the revision\n")
			write(t, "/tools\n", rust, ".git", "info", "exclude")
			write(t, "an ignored file\n", rust, "tools", "notes")
			write(t, "first\n", root, "forge-ci.yaml")

			caller := engineadaptermock.NewMockCaller(t)
			answers(t, caller, found(revision, nil))

			_, err := revisioncontroller.New(caller, fsadapter.New(), gitadapter.New(gitThatBreaksAt{execadapter.New(), question})).
				Checkout(t.Context(), parse(t, factory), root, "abc123")
			require.Error(t, err)
			require.NotErrorIs(t, err, revisioncontroller.ErrWorkOfAPerson, "a question without an answer is no answer")
			requireThatNoMemberMoved(t, root)
			require.Equal(t, "first\n", contentOf(t, root, "forge-ci.yaml"))
		})
	}
}

func TestCheckoutMovesNoMemberWhenARecordCannotBeRead(t *testing.T) {
	t.Parallel()

	for _, record := range []string{"factory-generated.json", "dependency-locks.json"} {
		t.Run(record, func(t *testing.T) {
			t.Parallel()

			root, revision := twoMembers(t)
			write(t, "{", root, ".forge", record)

			_, err := checkoutOf(t, root, revision)
			require.ErrorContains(t, err, filepath.Join(root, ".forge", record))
			requireThatNoMemberMoved(t, root)
		})
	}
}
