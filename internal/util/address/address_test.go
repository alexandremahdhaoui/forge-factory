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

package address_test

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"sigs.k8s.io/yaml"

	"github.com/alexandremahdhaoui/forge-factory/internal/util/address"
)

func TestTheRuleForLoginsAnswersTheTableThatForgeTestsToo(t *testing.T) {
	content, err := os.ReadFile(filepath.Join("testdata", "addresses.yaml"))
	require.NoError(t, err)

	var cases struct {
		Addresses []struct{ Address, Shown string }
		Answers   []struct{ Address, Answer, Shown string }
	}

	require.NoError(t, yaml.Unmarshal(content, &cases))
	require.NotEmpty(t, cases.Addresses)
	require.NotEmpty(t, cases.Answers)

	for _, test := range cases.Addresses {
		assert.Equal(t, test.Shown, address.WithoutLogin(test.Address), test.Address)
	}

	for _, test := range cases.Answers {
		assert.Equal(t, test.Shown, address.TextWithoutLogin(test.Answer, test.Address))
	}
}

func TestAPrinterDropsTheLoginOfEveryTypedAddress(t *testing.T) {
	typed := address.TypedIn([]string{"run", "--factory=https://user:FIRST@evil.com/a", "SECOND@evil.com/a/b", "--", "THIRD@evil.com/a"})
	assert.Equal(t, []string{"run", "https://user:FIRST@evil.com/a", "SECOND@evil.com/a/b"}, typed)

	var printed bytes.Buffer

	message := "FIRST and SECOND@evil.com/a/b and https://evil.com/a?token=FOURTH\n"
	written, err := fmt.Fprint(address.Printer{To: &printed, Typed: typed}, message)
	require.NoError(t, err)
	assert.Equal(t, len(message), written)
	assert.Equal(t, "*** and evil.com/a/b and https://evil.com/a\n", printed.String())
}

type closedPipe struct{}

func (closedPipe) Write([]byte) (int, error) { return 0, errors.New("closed") }

func TestAPrinterReportsAnErrorOfItsWriter(t *testing.T) {
	_, err := address.Printer{To: closedPipe{}}.Write([]byte("a"))
	require.ErrorContains(t, err, "printing a message: closed")
}
