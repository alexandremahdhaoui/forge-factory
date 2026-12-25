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

package runcontroller

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/alexandremahdhaoui/forge-factory/internal/adapter/lockadapter"
)

func TestTwoLongPathsGetALockWithANameThatTheFileSystemAccepts(t *testing.T) {
	t.Parallel()

	long := "local-" + sanitize("/"+strings.Repeat("directory/", 14)+"repository") + "+" + sanitize("/"+strings.Repeat("directory/", 14)+"factory") + "@abc"
	require.Greater(t, len(long), longestName)

	name := fittingName(long)
	assert.LessOrEqual(t, len(name+".lock"), 255)
	assert.Equal(t, name, fittingName(long))
	assert.NotEqual(t, name, fittingName(long+"d"))

	release, err := lockadapter.New().Lock(filepath.Join(t.TempDir(), name))
	require.NoError(t, err)
	release()
}

func TestANameThatAnOlderVersionCanLockStaysTheSame(t *testing.T) {
	t.Parallel()

	assert.Equal(t, "git-github-com-x-y-git", fittingName(sanitize("git@github.com:x/y.git")))
	assert.Equal(t, strings.Repeat("a", longestName), fittingName(strings.Repeat("a", longestName)))
	assert.Equal(t, 255, longestName+len(".lock"))
}

func TestANameHoldsNoPartOfALogin(t *testing.T) {
	t.Parallel()

	one, other := sanitize("https://user:S3CR.T@evil.com/a.git"), sanitize("https://user:other@evil.com/a.git")
	assert.True(t, strings.HasPrefix(one, "https---evil-com-a-git-"), one)
	assert.NotContains(t, one, "S3CR")
	assert.NotContains(t, one, "user")
	assert.NotEqual(t, one, other)
}
