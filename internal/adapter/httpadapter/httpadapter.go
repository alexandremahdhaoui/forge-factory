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

package httpadapter

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	tries     = 5
	firstWait = 2 * time.Second
)

type Client interface {
	Get(ctx context.Context, url string) ([]byte, error)
}

type HTTP struct {
	client *http.Client
	sleep  func(time.Duration)
	log    func(format string, values ...any)
}

var _ Client = (*HTTP)(nil)

func New(sleep func(time.Duration), log func(format string, values ...any)) *HTTP {
	return &HTTP{client: &http.Client{}, sleep: sleep, log: log}
}

type received struct {
	body      []byte
	strongTag string
}

func (h *HTTP) Get(ctx context.Context, url string) ([]byte, error) {
	var held received

	wait := firstWait

	for try := 1; ; try++ {
		next, mayPass, err := h.receive(ctx, url, held)

		switch {
		case err == nil:
			return next.body, nil
		case !mayPass || ctx.Err() != nil:
			return nil, err
		case try == tries:
			return nil, fmt.Errorf("%w. All %d tries failed", err, tries)
		}

		h.log("try %d of %d failed, the next try starts in %s and continues after %d bytes: %v", try, tries, wait, len(next.body), err)
		h.sleep(wait)

		held = next
		wait *= 2
	}
}

func (h *HTTP) receive(ctx context.Context, url string, held received) (next received, mayPass bool, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return received{}, false, fmt.Errorf("building the request for %s: %w", url, err)
	}

	continues := len(held.body) > 0
	if continues {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", len(held.body)))

		if held.strongTag != "" {
			req.Header.Set("If-Range", held.strongTag)
		}
	}

	res, err := h.client.Do(req)
	if err != nil {
		return held, true, fmt.Errorf("fetching %s: %w", url, err)
	}

	defer func() { _ = res.Body.Close() }()

	refused := fmt.Errorf("fetching %s: status %d", url, res.StatusCode)
	sizeOfTheFile := "*"

	switch {
	case res.StatusCode == http.StatusOK:
		held = received{strongTag: strongTagOf(res)}
	case continues && res.StatusCode == http.StatusRequestedRangeNotSatisfiable:
		return received{}, true, refused
	case continues && res.StatusCode == http.StatusPartialContent:
		answered := res.Header.Get("Content-Range")
		if !strings.HasPrefix(answered, fmt.Sprintf("bytes %d-", len(held.body))) {
			return received{}, true, fmt.Errorf("fetching %s: the server answered the range %q to a request for the bytes after %d", url, answered, len(held.body))
		}

		_, sizeOfTheFile, _ = strings.Cut(answered, "/")
	default:
		return held, res.StatusCode >= http.StatusInternalServerError, refused
	}

	rest, err := io.ReadAll(res.Body)
	held.body = append(held.body, rest...)

	if err != nil && res.Uncompressed {
		held = received{}
	}

	if err != nil {
		return held, true, fmt.Errorf("reading %s: %w", url, err)
	}

	if sizeOfTheFile != "*" && sizeOfTheFile != strconv.Itoa(len(held.body)) {
		return held, true, fmt.Errorf("reading %s: the server sent %d bytes of a file with %s bytes", url, len(held.body), sizeOfTheFile)
	}

	return held, true, nil
}

func strongTagOf(res *http.Response) string {
	tag := res.Header.Get("ETag")
	if strings.HasPrefix(tag, "W/") {
		return ""
	}

	return tag
}
