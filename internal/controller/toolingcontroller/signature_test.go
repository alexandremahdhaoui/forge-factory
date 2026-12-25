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
	"crypto/mldsa"
	"errors"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/alexandremahdhaoui/forge-factory/internal/controller/toolingcontroller"
	"github.com/alexandremahdhaoui/forge/pkg/engineregistry"
)

var keyOfThePipeline = ed25519.NewKeyFromSeed(make([]byte, ed25519.SeedSize))

func secondKeyOfThePipeline() *mldsa.PrivateKey {
	key, err := mldsa.NewPrivateKey(mldsa.MLDSA65(), make([]byte, mldsa.PrivateKeySize))
	if err != nil {
		panic(err)
	}

	return key
}

func knownKeys() (engineregistry.Keys, error) {
	return engineregistry.Keys{
		Ed25519: []ed25519.PublicKey{keyOfThePipeline.Public().(ed25519.PublicKey)},
		MLDSA65: []*mldsa.PublicKey{secondKeyOfThePipeline().PublicKey()},
	}, nil
}

func signaturesOfThePipeline(index []byte) map[string][]byte {
	second, err := secondKeyOfThePipeline().SignDeterministic(index, nil)
	if err != nil {
		panic(err)
	}

	return map[string][]byte{
		engineregistry.SignatureFile:        ed25519.Sign(keyOfThePipeline, index),
		engineregistry.SignatureFileMLDSA65: second,
	}
}

type sourceWithout struct {
	mapSource

	file string
}

func (s sourceWithout) Fetch(name string) ([]byte, error) {
	if name == s.file {
		return nil, errors.New("404 Not Found")
	}

	return s.mapSource.Fetch(name)
}

func TestSyncRefusesADistributionWhenOneOfTheTwoSignaturesProvesNothing(t *testing.T) {
	t.Parallel()

	proven := distribution(t, "abc123def456", map[string]string{"forge": "the-proven-binary"})

	for _, file := range []string{engineregistry.SignatureFile, engineregistry.SignatureFileMLDSA65} {
		changed := distribution(t, "abc123def456", map[string]string{"forge": "another binary with a matching digest"})
		changed[file] = signaturesOfThePipeline(proven[engineregistry.IndexFile])[file]

		for want, source := range map[string]toolingcontroller.Fetcher{
			"nothing proves the content of the registry, because its signature " + file + " is wrong": changed,
			"fetching the signature " + file + " of the distribution":                                 sourceWithout{proven, file},
		} {
			store := t.TempDir()

			_, err := apply(t, toolingcontroller.Request{StoreDir: store, Source: source, Platform: "linux/amd64"})
			require.ErrorContains(t, err, want)
			require.NoDirExists(t, filepath.Join(store, "blobs"))
		}
	}
}
