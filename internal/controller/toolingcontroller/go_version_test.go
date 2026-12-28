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

package toolingcontroller_test

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/alexandremahdhaoui/forge-factory/internal/adapter/execadapter"
	"github.com/alexandremahdhaoui/forge-factory/internal/adapter/fsadapter"
	"github.com/alexandremahdhaoui/forge-factory/internal/adapter/lockadapter"
	"github.com/alexandremahdhaoui/forge-factory/internal/controller/toolingcontroller"
	"github.com/alexandremahdhaoui/forge-factory/internal/mocks/execadaptermock"
)

func builtWith(t *testing.T, root, goVersion, toolchain string) (*execadaptermock.MockRunner, *[]map[string]string) {
	t.Helper()

	builds := &[]map[string]string{}
	runner := execadaptermock.NewMockRunner(t)

	runner.EXPECT().
		RunEnv(mock.Anything, root, map[string]string{"GOWORK": ""}, "go", "env", "GOVERSION", "GOTOOLCHAIN").
		Return(execadapter.Result{Stdout: goVersion + "\n" + toolchain + "\n"}, nil).Maybe()
	runner.EXPECT().
		RunEnv(mock.Anything, "", mock.Anything, "go", "install", mock.Anything).
		RunAndReturn(func(_ context.Context, _ string, env map[string]string, _ string, _ ...string) (execadapter.Result, error) {
			*builds = append(*builds, env)

			return execadapter.Result{}, os.WriteFile(filepath.Join(env["GOBIN"], "tool"), []byte("built with "+goVersion), 0o755)
		}).Maybe()

	return runner, builds
}

func provision(t *testing.T, runner execadapter.Runner, root, store string) toolingcontroller.BinaryReport {
	t.Helper()

	report, err := toolingcontroller.New(fsadapter.New(), runner, lockadapter.New(), knownKeys).
		ProvisionBinaries(context.Background(), root, store, []toolingcontroller.Binary{mockery})
	require.NoError(t, err)

	return report
}

func contentOf(t *testing.T, path string) string {
	t.Helper()

	content, err := os.ReadFile(path)
	require.NoError(t, err)

	return string(content)
}

func TestAStoredToolIsBuiltAgainWhenTheWorkspaceMovesToAnotherGo(t *testing.T) {
	t.Parallel()

	root, store := t.TempDir(), t.TempDir()
	linked := filepath.Join(root, ".forge", "bin", "mockery")

	older, _ := builtWith(t, root, "go1.26.5", "auto")
	assert.Equal(t, []string{"mockery"}, provision(t, older, root, store).Installed)

	built, err := filepath.EvalSymlinks(linked)
	require.NoError(t, err)

	newer, _ := builtWith(t, root, "go1.27.5", "auto")
	assert.Equal(t, []string{"mockery"}, provision(t, newer, root, store).Installed)
	assert.Equal(t, "built with go1.27.5", contentOf(t, linked))
	assert.Equal(t, "built with go1.26.5", contentOf(t, built), "the older tool stays in the store")

	assert.Equal(t, []string{"mockery"}, provision(t, older, root, store).Reused)
	assert.Equal(t, "built with go1.26.5", contentOf(t, linked))
}

func TestAToolThatWasStoredWithoutAVersionOfGoIsBuiltAgainAndStays(t *testing.T) {
	t.Parallel()

	root, store := t.TempDir(), t.TempDir()
	stored := filepath.Join(store, "tools", "github.com-vektra-mockery-v3@v3.5.5", runtime.GOOS+"-"+runtime.GOARCH, "mockery")

	require.NoError(t, os.MkdirAll(filepath.Dir(stored), 0o755))
	require.NoError(t, os.WriteFile(stored, []byte("built with an unknown go"), 0o755))

	runner, _ := builtWith(t, root, "go1.27.5", "auto")
	assert.Equal(t, []string{"mockery"}, provision(t, runner, root, store).Installed)
	assert.Equal(t, "built with go1.27.5", contentOf(t, filepath.Join(root, ".forge", "bin", "mockery")))
	assert.Equal(t, "built with an unknown go", contentOf(t, stored))
}

func TestAToolIsBuiltWithTheGoOfTheWorkspace(t *testing.T) {
	t.Parallel()

	for name, test := range map[string]struct{ goVersion, toolchain, want string }{
		"go may load another version":        {"go1.27.5", "auto", "go1.27.5+auto"},
		"the setting names a lowest version": {"go1.27.5", "go1.26.5+auto", "go1.27.5+auto"},
		"go searches its versions in PATH":   {"go1.27.5", "path", "go1.27.5+path"},
		"go searches a lowest version there": {"go1.27.5", "go1.26.5+path", "go1.27.5+path"},
		"go stays at the installed version":  {"go1.26.5", "local", ""},
		"the setting names one version":      {"go1.26.5", "go1.26.5", ""},
		"go is built from its source":        {"devel go1.28-4c9f1ab", "auto", ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			root := t.TempDir()
			runner, builds := builtWith(t, root, test.goVersion, test.toolchain)
			provision(t, runner, root, t.TempDir())

			require.Len(t, *builds, 1)
			assert.Equal(t, test.want, (*builds)[0]["GOTOOLCHAIN"])
		})
	}
}

func TestAToolIsNotBuiltWhenGoDoesNotNameItsVersion(t *testing.T) {
	t.Parallel()

	for name, test := range map[string]struct {
		answer execadapter.Result
		want   string
	}{
		"go fails":           {execadapter.Result{ExitCode: 1, Stderr: "go.work needs go 1.99"}, "go.work needs go 1.99"},
		"go answers nothing": {execadapter.Result{Stdout: "\n"}, "names no version"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			runner := execadaptermock.NewMockRunner(t)
			runner.EXPECT().
				RunEnv(mock.Anything, mock.Anything, mock.Anything, "go", "env", "GOVERSION", "GOTOOLCHAIN").
				Return(test.answer, nil).Once()

			_, err := toolingcontroller.New(fsadapter.New(), runner, lockadapter.New(), knownKeys).
				ProvisionBinaries(context.Background(), t.TempDir(), t.TempDir(), []toolingcontroller.Binary{mockery})
			require.ErrorContains(t, err, "asking go for the version of the workspace")
			require.ErrorContains(t, err, test.want)
		})
	}
}
