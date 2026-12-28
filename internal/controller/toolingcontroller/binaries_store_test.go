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
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/alexandremahdhaoui/forge-factory/internal/adapter/fsadapter"
	"github.com/alexandremahdhaoui/forge-factory/internal/adapter/lockadapter"
	"github.com/alexandremahdhaoui/forge-factory/internal/controller/toolingcontroller"
)

var mockery = toolingcontroller.Binary{
	Name: "mockery", Module: "github.com/vektra/mockery/v3", Version: "v3.5.5",
}

func TestAProvisionedBinaryIsKeyedByItsPlatformAndItsGo(t *testing.T) {
	t.Parallel()

	store := t.TempDir()
	runner := goRunner(t)
	goInstallFake(t, runner, "built-here")

	_, err := toolingcontroller.New(fsadapter.New(), runner, lockadapter.New(), knownKeys).
		ProvisionBinaries(context.Background(), t.TempDir(), store, []toolingcontroller.Binary{mockery})
	require.NoError(t, err)

	entry := filepath.Join(store, "tools", "github.com-vektra-mockery-v3@v3.5.5",
		runtime.GOOS+"-"+runtime.GOARCH+"-go1.27.5", "mockery")
	built, err := os.ReadFile(entry)
	require.NoError(t, err, "the entry lives under its platform and its go")
	assert.Equal(t, "built-here", string(built))

	_, err = os.Stat(filepath.Join(store, "tools", "github.com-vektra-mockery-v3@v3.5.5", "mockery"))
	require.True(t, os.IsNotExist(err), "nothing is keyed by name alone any more")
}

type unlockable struct{}

func (unlockable) Lock(string) (func(), error) {
	return nil, errors.New("the store is on a filesystem that cannot lock")
}

func TestAStoreThatCannotBeLockedIsNotBuiltInto(t *testing.T) {
	t.Parallel()

	_, err := toolingcontroller.New(fsadapter.New(), goRunner(t), unlockable{}, knownKeys).
		ProvisionBinaries(context.Background(), t.TempDir(), t.TempDir(), []toolingcontroller.Binary{mockery})
	require.ErrorContains(t, err, "locking the store for mockery")
	require.ErrorContains(t, err, "cannot lock")
}

func TestConcurrentProvisionsOfOneBinaryBuildItOnce(t *testing.T) {
	t.Parallel()

	store := t.TempDir()
	runner := goRunner(t)
	goInstallFake(t, runner, "built-once")

	c := toolingcontroller.New(fsadapter.New(), runner, lockadapter.New(), knownKeys)

	var (
		wg      sync.WaitGroup
		mu      sync.Mutex
		reports []toolingcontroller.BinaryReport
	)

	for range 4 {
		wg.Add(1)

		go func() {
			defer wg.Done()

			report, err := c.ProvisionBinaries(context.Background(), t.TempDir(), store,
				[]toolingcontroller.Binary{mockery})
			require.NoError(t, err)

			mu.Lock()
			reports = append(reports, report)
			mu.Unlock()
		}()
	}

	wg.Wait()

	installed := 0
	for _, r := range reports {
		installed += len(r.Installed)
	}

	assert.Equal(t, 1, installed, "one build; every other provision reused it")
	assert.Len(t, reports, 4)
}
