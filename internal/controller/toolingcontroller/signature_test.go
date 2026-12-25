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
	"crypto/ed25519"
	"errors"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/alexandremahdhaoui/forge-factory/internal/controller/toolingcontroller"
	"github.com/alexandremahdhaoui/forge/pkg/engineregistry"
)

var keyOfThePipeline = ed25519.NewKeyFromSeed(make([]byte, ed25519.SeedSize))

func knownKeys() ([]ed25519.PublicKey, error) {
	return []ed25519.PublicKey{keyOfThePipeline.Public().(ed25519.PublicKey)}, nil
}

type sourceWithoutSignature struct{ mapSource }

func (s sourceWithoutSignature) Fetch(name string) ([]byte, error) {
	if name == engineregistry.SignatureFile {
		return nil, errors.New("404 Not Found")
	}

	return s.mapSource.Fetch(name)
}

func TestSyncRefusesADistributionThatThePipelineDidNotSign(t *testing.T) {
	t.Parallel()

	proven := distribution(t, "abc123def456", map[string]string{"forge": "the-proven-binary"})
	changed := distribution(t, "abc123def456", map[string]string{"forge": "another binary with a matching digest"})
	changed[engineregistry.SignatureFile] = ed25519.Sign(keyOfThePipeline, proven[engineregistry.IndexFile])

	for want, source := range map[string]toolingcontroller.Fetcher{
		"nothing proves the content of the registry, because its signature is wrong": changed,
		"fetching the signature index.json.sig of the distribution":                  sourceWithoutSignature{proven},
	} {
		store := t.TempDir()

		_, err := apply(t, toolingcontroller.Request{StoreDir: store, Source: source, Platform: "linux/amd64"})
		require.ErrorContains(t, err, want)
		require.NoDirExists(t, filepath.Join(store, "blobs"))
	}
}
