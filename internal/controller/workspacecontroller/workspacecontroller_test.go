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

package workspacecontroller_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/alexandremahdhaoui/forge-factory/internal/controller/clonecontroller"
	"github.com/alexandremahdhaoui/forge-factory/internal/controller/copiescontroller"
	"github.com/alexandremahdhaoui/forge-factory/internal/controller/revisioncontroller"
	"github.com/alexandremahdhaoui/forge-factory/internal/controller/runcontroller"
	"github.com/alexandremahdhaoui/forge-factory/internal/controller/synccontroller"
	"github.com/alexandremahdhaoui/forge-factory/internal/controller/workspacecontroller"
	"github.com/alexandremahdhaoui/forge-factory/internal/mocks/clonecontrollermock"
	"github.com/alexandremahdhaoui/forge-factory/internal/mocks/copiescontrollermock"
	"github.com/alexandremahdhaoui/forge-factory/internal/mocks/fsadaptermock"
	"github.com/alexandremahdhaoui/forge-factory/internal/mocks/revisioncontrollermock"
	"github.com/alexandremahdhaoui/forge-factory/internal/mocks/runcontrollermock"
	"github.com/alexandremahdhaoui/forge-factory/internal/mocks/synccontrollermock"
	"github.com/alexandremahdhaoui/forge-factory/pkg/config"
)

const (
	factoryFile = "/w/forge-factory.yaml"

	factory = `version: "1"
name: golden
repos:
  - name: golden-go
    url: u
    languages:
      - go
engines:
  - alias: go
    engine: forge://example.com/lang-go
dependencies:
  go:
    sigs.k8s.io/yaml: v1.6.0
`
)

func parsed(t *testing.T) config.Factory {
	t.Helper()

	f, err := config.Parse([]byte(factory))
	require.NoError(t, err)

	return f
}

func TestABumpSyncsBeforeItLocks(t *testing.T) {
	t.Parallel()

	files, copies, syncer := fsadaptermock.NewMockFS(t), copiescontrollermock.NewMockKeeper(t), synccontrollermock.NewMockSyncer(t)
	files.EXPECT().ReadFile(factoryFile).Return([]byte(factory), nil).Once()
	copies.EXPECT().Read(mock.Anything, factoryFile, "/w").Return(copiescontroller.Copies{RootCopy: factoryFile, Content: []byte(factory)}, nil).Once()
	copies.EXPECT().Write(mock.Anything, mock.Anything).Return(nil).Once()

	var steps []string

	step := func(name string) func(context.Context, config.Factory, string, string) (synccontroller.Report, error) {
		return func(_ context.Context, f config.Factory, root, _ string) (synccontroller.Report, error) {
			steps = append(steps, name+" "+f.Dependencies["go"]["sigs.k8s.io/yaml"].Version)

			return synccontroller.Report{Root: root}, nil
		}
	}
	syncer.EXPECT().Sync(mock.Anything, mock.Anything, "/w", "").RunAndReturn(step("sync")).Once()
	syncer.EXPECT().Lock(mock.Anything, mock.Anything, "/w", "").RunAndReturn(step("lock")).Once()

	_, err := workspacecontroller.New(workspacecontroller.Parts{Files: files, Copies: copies, Sync: syncer}).
		Bump(t.Context(), workspacecontroller.Input{Config: factoryFile}, "sigs.k8s.io/yaml", "v1.7.0")
	require.NoError(t, err)
	assert.Equal(t, []string{"sync v1.7.0", "lock v1.7.0"}, steps)
}

func TestACheckoutRestoresTheLocksOfTheRevisionThatItFound(t *testing.T) {
	t.Parallel()

	files, revise, syncer := fsadaptermock.NewMockFS(t), revisioncontrollermock.NewMockReviser(t), synccontrollermock.NewMockSyncer(t)
	files.EXPECT().ReadFile(factoryFile).Return([]byte(factory), nil).Once()
	revise.EXPECT().Checkout(mock.Anything, mock.Anything, "/w", "latest").Return(revisioncontroller.Result{Revision: "abc123"}, nil).Once()
	syncer.EXPECT().Sync(mock.Anything, mock.Anything, "/w", "").Return(synccontroller.Report{Root: "/w"}, nil).Once()
	revise.EXPECT().RestoreLocks(mock.Anything, mock.Anything, "/w", "abc123").Return([]string{"golden-go/go.sum"}, nil).Once()

	text, err := workspacecontroller.New(workspacecontroller.Parts{Files: files, Revise: revise, Sync: syncer}).
		Checkout(t.Context(), workspacecontroller.Input{Config: factoryFile}, "latest")
	require.NoError(t, err)
	assert.Contains(t, text, "restored lock golden-go/go.sum\n")
}

func TestABootstrapWithAFailedSyncStillNamesTheClonedMembers(t *testing.T) {
	t.Parallel()

	runner, clone, syncer := runcontrollermock.NewMockRunner(t), clonecontrollermock.NewMockCloner(t), synccontrollermock.NewMockSyncer(t)
	request := runcontroller.BootstrapRequest{Factory: "u", Dir: "dest"}
	runner.EXPECT().Bootstrap(mock.Anything, request).Return(parsed(t), "/abs/dest", nil).Once()
	clone.EXPECT().Clone(mock.Anything, mock.Anything, "/abs/dest").
		Return(clonecontroller.Report{Root: "/abs/dest", Cloned: []string{"golden-go"}}, nil).Once()
	syncer.EXPECT().Sync(mock.Anything, mock.Anything, "/abs/dest", "").Return(synccontroller.Report{}, assert.AnError).Once()

	text, err := workspacecontroller.New(workspacecontroller.Parts{Run: runner, Clone: clone, Sync: syncer}).
		Bootstrap(t.Context(), workspacecontroller.Input{}, request)
	require.ErrorIs(t, err, assert.AnError)
	assert.Contains(t, text, "golden-go")
}

func TestABootstrapPrunesThePinsOfTheFactoryFileBelowTheNewRoot(t *testing.T) {
	t.Parallel()

	runner, clone := runcontrollermock.NewMockRunner(t), clonecontrollermock.NewMockCloner(t)
	copies, syncer := copiescontrollermock.NewMockKeeper(t), synccontrollermock.NewMockSyncer(t)
	request := runcontroller.BootstrapRequest{Factory: "u", Dir: "dest"}
	runner.EXPECT().Bootstrap(mock.Anything, request).Return(parsed(t), "/abs/dest", nil).Once()
	clone.EXPECT().Clone(mock.Anything, mock.Anything, "/abs/dest").Return(clonecontroller.Report{Root: "/abs/dest"}, nil).Once()
	copies.EXPECT().Read(mock.Anything, "/abs/dest/forge-factory.yaml", "/abs/dest").Return(copiescontroller.Copies{Content: []byte(factory)}, nil).Once()
	syncer.EXPECT().Sync(mock.Anything, mock.Anything, "/abs/dest", "").Return(synccontroller.Report{Root: "/abs/dest"}, nil).Once()

	_, err := workspacecontroller.New(workspacecontroller.Parts{Run: runner, Clone: clone, Copies: copies, Sync: syncer}).
		Bootstrap(t.Context(), workspacecontroller.Input{PrunePins: true}, request)
	require.NoError(t, err)
}
