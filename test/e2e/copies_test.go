//go:build e2e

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

package e2e_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const deadPin = `
dependencies:
  go:
    sigs.k8s.io/yaml: { track: "1", pin: v1.5.0, mode: soft, reason: the register was late }
`

func (ws addWorkspace) edit(t *testing.T, change func(string) string) {
	t.Helper()

	next := change(read(t, ws.source))
	write(t, ws.source, next)
	write(t, ws.rootCopy, next)
}

func (ws addWorkspace) declare(t *testing.T, name, remote string) {
	t.Helper()

	ws.edit(t, func(content string) string {
		return strings.Replace(content, "\n# Every language", "  - name: "+name+"\n    url: "+remote+"\n\n# Every language", 1)
	})
}

func placeSource(t *testing.T, root string) string {
	t.Helper()

	source := filepath.Join(root, "sample-web", "workspace", "forge-factory.yaml")
	require.NoError(t, os.MkdirAll(filepath.Dir(source), 0o755))
	write(t, source, read(t, filepath.Join(root, "forge-factory.yaml")))

	return source
}

func TestPrunePinsRemovesADeadPinFromTheSourceAndFromTheRootCopy(t *testing.T) {
	ws := newAddWorkspace(t)
	remote := ws.remote(t, "sample-register", map[string]string{
		"index/go/sigs.k8s.io/yaml/1.json": `{"prefix":"1","current":"v1.6.0","outcome":"clean"}`,
	})
	goMember := ws.remote(t, "sample-go", map[string]string{
		"forge.yaml": "name: sample-go\nfactory:\n  module: example.com/sample\n  goVersion: \"1.26\"\n",
		"go.mod":     sampleGoMod,
		"main.go":    goSource,
	})

	ws.declare(t, "sample-register", remote)
	ws.declare(t, "sample-go", goMember+"\n    languages: [go]")
	ws.edit(t, func(content string) string { return content + "\nregister:\n  url: " + remote + "\n" + deadPin })
	mustRun(t, ws.root, "clone")
	require.Contains(t, read(t, ws.source), "v1.5.0")

	out := mustRun(t, ws.root, "sync", "--prune-pins")
	assert.Contains(t, out, "pruned a dead pin")
	assert.NotContains(t, read(t, ws.source), "v1.5.0")
	assert.Equal(t, read(t, ws.source), read(t, ws.rootCopy))
}

func TestACommandThatEditsTheFactoryFileChangesNoFileWhenItCannotEditBothCopies(t *testing.T) {
	refusals := map[string]struct {
		spoil  func(t *testing.T, root, source string)
		reason string
	}{
		"the source is missing": {
			spoil:  func(t *testing.T, _, source string) { require.NoError(t, os.Remove(source)) },
			reason: "no member contains workspace/forge-factory.yaml",
		},
		"two members contain a source": {
			spoil: func(t *testing.T, root, source string) {
				second := filepath.Join(root, "sample-go", "workspace")
				require.NoError(t, os.MkdirAll(second, 0o755))
				write(t, filepath.Join(second, "forge-factory.yaml"), read(t, source))
			},
			reason: "more than one member contains workspace/forge-factory.yaml: sample-go, sample-web",
		},
		"the copies differ": {
			spoil:  func(t *testing.T, _, source string) { write(t, source, read(t, source)+"# an edit\n") },
			reason: "the factory file and its source differ",
		},
	}

	commands := map[string][]string{
		"add":               {"add", "sample-two", "git@github.com:x/sample-two.git"},
		"bump":              {"bump", "go:sigs.k8s.io/yaml", "v1.5.0"},
		"sync --prune-pins": {"sync", "--prune-pins"},
	}

	for name, refusal := range refusals {
		for command, args := range commands {
			t.Run(command+" when "+name, func(t *testing.T) {
				root := workspace(t)
				refusal.spoil(t, root, placeSource(t, root))

				before := snapshot(t, root)

				out, err := run(t, root, args...)
				require.Error(t, err, out)
				assert.Contains(t, out, refusal.reason)
				assert.Equal(t, before, snapshot(t, root))
			})
		}
	}
}
