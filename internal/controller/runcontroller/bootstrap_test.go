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

package runcontroller_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/alexandremahdhaoui/forge-factory/internal/controller/runcontroller"
	"github.com/alexandremahdhaoui/forge-factory/internal/util/address"
	"github.com/stretchr/testify/require"
)

const (
	olderState = "an older state of the project\n"
	newerState = "a newer state of the project\n"
)

func factoryWithTwoStates(t *testing.T) string {
	t.Helper()

	_, factory, _ := universe(t)

	for _, state := range []string{olderState, newerState} {
		write(t, filepath.Join(factory, "workspace", "FOLLOWUP.md"), state)
		gitIn(t, factory, "add", ".")
		gitIn(t, factory, "commit", "-qm", "another state")
	}

	return factory
}

func bootstrapInto(t *testing.T, factory, workspace string) error {
	t.Helper()

	h := newHarness(t)
	_, _, err := h.c.Bootstrap(t.Context(), runcontroller.BootstrapRequest{
		Factory: address.Remote(factory), Dir: workspace, CacheDir: h.cache, Quiet: true,
	})

	return err
}

func contentOf(t *testing.T, path string) string {
	t.Helper()

	raw, err := os.ReadFile(path)
	require.NoError(t, err)

	return string(raw)
}

func TestBootstrapReplacesAFileWithAnyContentThatTheFactoryRepositoryEverHeld(t *testing.T) {
	workspace := t.TempDir()
	followup := filepath.Join(workspace, "FOLLOWUP.md")
	write(t, followup, olderState)

	require.NoError(t, bootstrapInto(t, factoryWithTwoStates(t), workspace))
	require.Equal(t, newerState, contentOf(t, followup))
}

func TestBootstrapNamesEachFileWithAChangeOfAPersonAndItsCommandKeepsThem(t *testing.T) {
	factory := factoryWithTwoStates(t)
	workspace := t.TempDir()
	followup := filepath.Join(workspace, "FOLLOWUP.md")
	pipeline := filepath.Join(workspace, "forge-ci.yaml")
	declaration := filepath.Join(workspace, "forge-factory.yaml")
	write(t, followup, olderState+"a line of a person\n")
	write(t, followup+".bak", "an older backup\n")
	write(t, pipeline, "a pipeline of a person\n")

	err := bootstrapInto(t, factory, workspace)
	require.ErrorIs(t, err, runcontroller.ErrOnlyCopy)
	require.ErrorContains(t, err, ": FOLLOWUP.md, forge-ci.yaml\n")
	require.NoFileExists(t, declaration, "a refused bootstrap writes nothing")
	require.Equal(t, olderState+"a line of a person\n", contentOf(t, followup))

	require.ErrorContains(t, err, "In the directory "+workspace+" run: mv FOLLOWUP.md FOLLOWUP.md.bak.2 && "+
		"mv forge-ci.yaml forge-ci.yaml.bak && forge-factory bootstrap "+factory+" "+workspace)
	require.NoError(t, os.Rename(followup, followup+".bak.2"))
	require.NoError(t, os.Rename(pipeline, pipeline+".bak"))
	require.NoError(t, bootstrapInto(t, factory, workspace))
	require.Equal(t, newerState, contentOf(t, followup))
	require.Equal(t, olderState+"a line of a person\n", contentOf(t, followup+".bak.2"))
}

func TestBootstrapFromAShallowCloneRefusesAContentThatItsHistoryMisses(t *testing.T) {
	shallow := filepath.Join(t.TempDir(), "shallow")
	gitIn(t, t.TempDir(), "clone", "-q", "--depth=1", "file://"+factoryWithTwoStates(t), shallow)

	workspace := t.TempDir()
	followup := filepath.Join(workspace, "FOLLOWUP.md")
	write(t, followup, olderState)

	err := bootstrapInto(t, shallow, workspace)
	require.ErrorIs(t, err, runcontroller.ErrOnlyCopy)
	require.ErrorContains(t, err, "A shallow clone misses older contents.")
	require.Equal(t, olderState, contentOf(t, followup))
}
