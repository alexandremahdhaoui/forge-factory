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
	"compress/gzip"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/alexandremahdhaoui/forge-factory/internal/adapter/httpadapter"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const content = "0123456789"

type download struct {
	t        *testing.T
	answers  []http.HandlerFunc
	requests []http.Header
	waits    []time.Duration
	lines    []string
	address  string
}

func downloadFrom(t *testing.T, answers ...http.HandlerFunc) *download {
	t.Helper()

	d := &download{t: t, answers: answers}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		at := len(d.requests)
		d.requests = append(d.requests, r.Header.Clone())

		if assert.Less(t, at, len(d.answers), "no further request is expected") {
			d.answers[at](w, r)
		}
	}))
	t.Cleanup(server.Close)

	d.address = server.URL + "/archive"

	return d
}

func (d *download) client() *httpadapter.HTTP {
	return httpadapter.New(
		func(wait time.Duration) { d.waits = append(d.waits, wait) },
		func(format string, values ...any) { d.lines = append(d.lines, fmt.Sprintf(format, values...)) },
	)
}

func (d *download) get() ([]byte, error) { return d.client().Get(d.t.Context(), d.address) }

func (d *download) ranges() []string {
	var ranges []string
	for _, request := range d.requests {
		ranges = append(ranges, request.Get("Range"))
	}

	return ranges
}

func breakAfter(sent string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", strconv.Itoa(len(content)))
		_, _ = w.Write([]byte(sent))
	}
}

func withTag(tag string, answer http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", tag)
		answer(w, r)
	}
}

func part(contentRange, body string, length int) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Range", contentRange)
		w.Header().Set("Content-Length", strconv.Itoa(length))
		w.WriteHeader(http.StatusPartialContent)
		_, _ = w.Write([]byte(body))
	}
}

func whole(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(content)) }

func status(code int) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(code) }
}

func breakBeforeTheAnswer(w http.ResponseWriter, _ *http.Request) {
	connection, _, err := http.NewResponseController(w).Hijack()
	if err == nil {
		_ = connection.Close()
	}
}

func breakInsideOfACompressedAnswer(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Encoding", "gzip")
	w.Header().Set("Content-Length", "1000")

	compressed := gzip.NewWriter(w)
	_, _ = compressed.Write([]byte("0123"))
	_ = compressed.Flush()
}

func TestABrokenDownloadContinuesAtTheBrokenPlace(t *testing.T) {
	t.Parallel()

	d := downloadFrom(t,
		withTag(`"one"`, breakAfter("0123")),
		part("bytes 4-9/10", "456", 6),
		status(http.StatusBadGateway),
		part("bytes 7-9/10", "789", 3),
	)

	body, err := d.get()
	require.NoError(t, err)
	require.Equal(t, content, string(body))
	require.Equal(t, []string{"", "bytes=4-", "bytes=7-", "bytes=7-"}, d.ranges())
	require.Equal(t, `"one"`, d.requests[3].Get("If-Range"))
	require.Equal(t, []time.Duration{2 * time.Second, 4 * time.Second, 8 * time.Second}, d.waits)
	require.Len(t, d.lines, 3)
	require.Contains(t, d.lines[0], "try 1 of 5 failed, the next try starts in 2s and continues after 4 bytes: reading "+d.address)
	require.Contains(t, d.lines[2], "continues after 7 bytes: fetching "+d.address+": status 502")
}

func TestAServerThatSendsTheRestInSmallPartsGetsAskedForEachPart(t *testing.T) {
	t.Parallel()

	d := downloadFrom(t, breakAfter("0123"), part("bytes 4-6/10", "456", 3), part("bytes 7-9/*", "789", 3))

	body, err := d.get()
	require.NoError(t, err)
	require.Equal(t, content, string(body))
	require.Equal(t, []string{"", "bytes=4-", "bytes=7-"}, d.ranges())
	require.Contains(t, d.lines[1], "the server sent 7 bytes of a file with 10 bytes")
}

func TestADownloadStartsAgainWhenTheServerDoesNotContinue(t *testing.T) {
	t.Parallel()

	for name, test := range map[string]struct {
		answers []http.HandlerFunc
		ranges  []string
	}{
		"the server ignores the range": {
			answers: []http.HandlerFunc{breakAfter("0123"), whole},
			ranges:  []string{"", "bytes=4-"},
		},
		"the server answers another range": {
			answers: []http.HandlerFunc{breakAfter("0123"), part("bytes 2-9/10", "23456789", 8), whole},
			ranges:  []string{"", "bytes=4-", ""},
		},
		"the server refuses the range": {
			answers: []http.HandlerFunc{breakAfter("0123"), status(http.StatusRequestedRangeNotSatisfiable), whole},
			ranges:  []string{"", "bytes=4-", ""},
		},
		"the connection broke before the first byte": {
			answers: []http.HandlerFunc{breakBeforeTheAnswer, whole},
			ranges:  []string{"", ""},
		},
		"the broken answer was compressed": {
			answers: []http.HandlerFunc{breakInsideOfACompressedAnswer, whole},
			ranges:  []string{"", ""},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			d := downloadFrom(t, test.answers...)

			body, err := d.get()
			require.NoError(t, err)
			require.Equal(t, content, string(body))
			require.Equal(t, test.ranges, d.ranges())
		})
	}
}

func TestAWeakTagNeverGuardsARange(t *testing.T) {
	t.Parallel()

	d := downloadFrom(t, withTag(`W/"one"`, breakAfter("0123")), part("bytes 4-9/10", "456789", 6))

	body, err := d.get()
	require.NoError(t, err)
	require.Equal(t, content, string(body))
	require.Empty(t, d.requests[1].Get("If-Range"))
}

func TestADownloadThatAlwaysBreaksStopsAfterFiveTries(t *testing.T) {
	t.Parallel()

	d := downloadFrom(t, slices.Repeat([]http.HandlerFunc{status(http.StatusServiceUnavailable)}, 5)...)

	_, err := d.get()
	require.ErrorContains(t, err, "status 503. All 5 tries failed")
	require.Len(t, d.requests, 5)
	require.Equal(t, []time.Duration{2 * time.Second, 4 * time.Second, 8 * time.Second, 16 * time.Second}, d.waits)
	require.Len(t, d.lines, 4)
}

func TestAStatusFrom400To499StopsAtOnce(t *testing.T) {
	t.Parallel()

	for _, code := range []int{http.StatusForbidden, http.StatusNotFound, http.StatusRequestedRangeNotSatisfiable} {
		d := downloadFrom(t, status(code))

		_, err := d.get()
		require.ErrorContains(t, err, fmt.Sprintf("status %d", code))
		require.Empty(t, d.waits)
	}
}

func TestACanceledDownloadGetsNoFurtherTry(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(t.Context())
	d := downloadFrom(t, func(w http.ResponseWriter, _ *http.Request) {
		cancel()
		w.WriteHeader(http.StatusBadGateway)
	})

	_, err := d.client().Get(ctx, d.address)
	require.Error(t, err)
	require.Empty(t, d.waits)
}
