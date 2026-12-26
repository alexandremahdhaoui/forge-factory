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
	"crypto"
	"crypto/mldsa"
	"errors"
	"path/filepath"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/alexandremahdhaoui/forge-factory/internal/controller/toolingcontroller"
	"github.com/alexandremahdhaoui/forge/pkg/engineregistry"
)

var keyOfThePipeline = sync.OnceValues(func() (*mldsa.PrivateKey, error) { return mldsa.GenerateKey(mldsa.MLDSA65()) })

func knownKeys() (engineregistry.Keys, error) {
	key, err := keyOfThePipeline()

	return engineregistry.Keys{key.Public()}, err
}

func signatureOf(index []byte) ([]byte, error) {
	key, err := keyOfThePipeline()
	if err != nil {
		return nil, err
	}

	return key.Sign(nil, index, crypto.Hash(0))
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
	signature, err := signatureOf(proven[engineregistry.IndexFile])
	require.NoError(t, err)

	changed[engineregistry.SignatureFile] = signature

	for want, source := range map[string]toolingcontroller.Fetcher{
		"its signature fits no public key of this program. For a newer release, install the newest forge": changed,
		"fetching the signature index.json.sig of the distribution":                                       sourceWithoutSignature{proven},
	} {
		store := t.TempDir()

		_, err := apply(t, toolingcontroller.Request{StoreDir: store, Source: source, Platform: "linux/amd64"})
		require.ErrorContains(t, err, want)
		require.NoDirExists(t, filepath.Join(store, "blobs"))
	}
}
