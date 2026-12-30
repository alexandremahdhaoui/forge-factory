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

package httpadapter_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestGetAnswersTheWholeBody(t *testing.T) {
	t.Parallel()

	d := downloadFrom(t, whole)

	body, err := d.get()
	require.NoError(t, err)
	require.Equal(t, content, string(body))
	require.Empty(t, d.lines)
}

func TestANon200NamesTheURLAndStatus(t *testing.T) {
	t.Parallel()

	d := downloadFrom(t, status(http.StatusForbidden))

	_, err := d.get()
	require.EqualError(t, err, "fetching "+d.address+": status 403")
}

func TestAnUnreachableServerIsAnError(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(nil)
	server.Close()

	d := &download{t: t, address: server.URL}

	_, err := d.get()
	require.ErrorContains(t, err, "fetching "+server.URL)
	require.ErrorContains(t, err, "All 5 tries failed")
}

func TestAMalformedURLIsAnErrorAtOnce(t *testing.T) {
	t.Parallel()

	d := &download{t: t, address: "http://\x7f bad url"}

	_, err := d.get()
	require.ErrorContains(t, err, "building the request")
	require.Empty(t, d.waits)
}
