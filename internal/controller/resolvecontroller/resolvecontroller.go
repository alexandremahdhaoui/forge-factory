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

package resolvecontroller

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	spec "github.com/alexandremahdhaoui/forge-register-spec/pkg/registertypes"
	"sigs.k8s.io/yaml"

	"github.com/alexandremahdhaoui/forge-factory/internal/adapter/fsadapter"
	"github.com/alexandremahdhaoui/forge-factory/internal/adapter/gitadapter"
	"github.com/alexandremahdhaoui/forge-factory/pkg/config"
)

var (
	ErrNoRegister   = errors.New("the register checkout is missing")
	ErrUnregistered = errors.New("not in the register")
	ErrAdvisory     = errors.New("security advisory")
	ErrExpired      = errors.New("pin expired")
	ErrDeprecated   = errors.New("deprecated past grace")
)

type Resolver interface {
	Resolve(ctx context.Context, f config.Factory, root, language string, deps map[string]config.DependencySpec) (map[string]string, []string, error)
	ResolveTool(ctx context.Context, f config.Factory, root, track string) (string, []string, error)
	ResolveMembers(ctx context.Context, f config.Factory, root, language string) (map[string]string, error)
}

type Controller struct {
	fs  fsadapter.FS
	git gitadapter.Git
	now func() time.Time

	warnedUnpushed map[string]bool

	reach reachability
}

var _ Resolver = (*Controller)(nil)

func New(fs fsadapter.FS, git gitadapter.Git, now func() time.Time, opts ...Option) *Controller {
	c := &Controller{
		fs: fs, git: git, now: now,
		warnedUnpushed: map[string]bool{},
	}

	for _, o := range opts {
		o(c)
	}

	return c
}

type Option func(*Controller)

func WithReachability(run func(ctx context.Context, dirs []string, stdin []byte) ([]byte, error)) Option {
	return func(c *Controller) { c.reach = reachability{run: run} }
}

type registerParams struct {
	Params struct {
		DeprecatedGraceDays int `json:"deprecatedGraceDays"`
	} `json:"params"`
}

type view struct {
	c         *Controller
	ctx       context.Context
	dir       string
	rev       string
	url       string
	requester string
}

func (v view) read(rel string) (string, bool, error) {
	if v.rev != "" {
		return v.c.git.Show(v.ctx, v.dir, v.rev, rel)
	}

	full := filepath.Join(v.dir, filepath.FromSlash(rel))

	exists, err := v.c.fs.Exists(full)
	if err != nil || !exists {
		return "", false, err
	}

	raw, err := v.c.fs.ReadFile(full)
	if err != nil {
		return "", false, err
	}

	return string(raw), true, nil
}

func (v view) list(rel string) ([]string, error) {
	if v.rev != "" {
		return v.c.git.LsTree(v.ctx, v.dir, v.rev, rel)
	}

	return v.c.fs.List(filepath.Join(v.dir, filepath.FromSlash(rel)))
}

func (c *Controller) Resolve(ctx context.Context, f config.Factory, root, language string, deps map[string]config.DependencySpec) (map[string]string, []string, error) {
	out := make(map[string]string, len(deps))

	var (
		notes   []string
		missing []error
	)

	names := make([]string, 0, len(deps))
	for name := range deps {
		names = append(names, name)
	}

	sort.Strings(names)

	for _, name := range names {
		d := deps[name]

		if !d.FromRegister() {
			out[name] = d.Version

			continue
		}

		version, entryNotes, err := c.resolveEntry(ctx, f, root, language, name, d)
		notes = append(notes, entryNotes...)

		if errors.Is(err, ErrUnregistered) {
			missing = append(missing, err)

			continue
		}

		if err != nil {
			return nil, notes, err
		}

		out[name] = version
	}

	if len(missing) > 0 {
		return nil, notes, errors.Join(missing...)
	}

	return out, notes, nil
}

func (c *Controller) ResolveTool(ctx context.Context, f config.Factory, root, track string) (string, []string, error) {
	ecosystem, pkg, ok := strings.Cut(track, ":")
	if !ok || ecosystem == "" || pkg == "" {
		return "", nil, fmt.Errorf("toolchain track %q is named <ecosystem>:<package>", track)
	}

	spec := config.DependencySpec{}

	if f.Toolchain != nil {
		for _, b := range f.Toolchain.Binaries {
			if b.Track == ecosystem+":"+pkg {
				spec.Acknowledge = b.Acknowledge

				break
			}
		}
	}

	return c.resolveEntry(ctx, f, root, ecosystem, pkg, spec)
}

func (c *Controller) resolveEntry(ctx context.Context, f config.Factory, root, language, name string, d config.DependencySpec) (string, []string, error) {
	dir, err := c.registerDir(f, root)
	if err != nil {
		return "", nil, err
	}

	v := view{c: c, ctx: ctx, dir: dir, rev: f.Register.Revision, url: f.Register.URL, requester: f.Name}

	var notes []string

	if note := c.unpushedNote(ctx, v); note != "" {
		notes = append(notes, note)
	}

	track, err := c.track(v, language, name, d)
	if err != nil {
		return "", notes, err
	}

	version := track.Current

	if d.Pin != "" {
		var pinNotes []string

		version, pinNotes, err = c.applyPin(v, language, name, d, track)
		notes = append(notes, pinNotes...)

		if err != nil {
			return "", notes, err
		}
	}

	gateNotes, gateErr := advisoryGate{
		language: language, name: name, track: track,
		acks: d.Acknowledge, now: c.now(),
		modules: memberDirs(f, root, language), reach: c.reach, ctx: ctx,
	}.decide()

	notes = append(notes, gateNotes...)

	if gateErr != nil {
		return "", notes, gateErr
	}

	if track.Deprecated != nil {
		note, err := c.deprecationNote(dir, language, name, track)
		if err != nil {
			return "", notes, err
		}

		notes = append(notes, note)
	}

	if d.Wraps != "" {
		version = fmt.Sprintf(d.Wraps, version)
	}

	return version, notes, nil
}

func (c *Controller) deprecationNote(dir, language, name string, track spec.Track) (string, error) {
	grace := c.graceWindow(dir)
	since := track.Deprecated.Since.Format("2006-01-02")

	if c.now().Sub(track.Deprecated.Since) <= grace {
		return fmt.Sprintf("%s:%s track %s is deprecated (%s) since %s - move to a successor track before %s",
			language, name, track.Prefix, track.Deprecated.Reason, since,
			track.Deprecated.Since.Add(grace).Format("2006-01-02")), nil
	}

	if ids := acknowledgedNoFixFindings(track); len(ids) > 0 {
		return fmt.Sprintf("%s:%s track %s is deprecated (%s) since %s and resolves because the factory acknowledges %s",
			language, name, track.Prefix, track.Deprecated.Reason, since, strings.Join(ids, ", ")), nil
	}

	return "", fmt.Errorf(
		"%s:%s track %s: %w: deprecated (%s) since %s, past the register's %s grace - move to a successor track",
		language, name, track.Prefix, ErrDeprecated, track.Deprecated.Reason, since, grace)
}

func acknowledgedNoFixFindings(track spec.Track) []string {
	if track.Deprecated.Reason != spec.NoFix || track.Advisory == nil {
		return nil
	}

	return track.Advisory.VulnIds
}

func (c *Controller) applyPin(v view, language, name string, d config.DependencySpec, track spec.Track) (string, []string, error) {
	where := fmt.Sprintf("%s:%s", language, name)

	if d.Mode == "hard" {
		if d.Expires != "" {
			expires, err := parseDate(d.Expires)
			if err != nil {
				return "", nil, fmt.Errorf("%s: reading expires %q: %w", where, d.Expires, err)
			}

			if c.now().After(expires) {
				return "", nil, fmt.Errorf(
					"%s: hard pin %s %w on %s (reason was: %s) - re-decide it or remove it",
					where, d.Pin, ErrExpired, d.Expires, d.Reason)
			}
		}

		return d.Pin, []string{fmt.Sprintf(
			"hard pin %s %s (reason: %s) - the register's track %s is at %s; this consumer is frozen, visibly",
			where, d.Pin, d.Reason, track.Prefix, track.Current)}, nil
	}

	if compareVersions(d.Pin, track.Current) > 0 {
		if c.cacheCheckout(v.dir) {
			return d.Pin, []string{fmt.Sprintf(
				"soft pin %s %s (reason: %s) is ahead of track %s (%s)",
				where, d.Pin, d.Reason, track.Prefix, track.Current)}, nil
		}

		key, filed, err := c.fileRequest(v, language, name, request{
			kind: spec.Upgrade, version: d.Pin, track: track.Prefix, reason: d.Reason,
		})
		if err != nil {
			return "", nil, err
		}

		return d.Pin, []string{fmt.Sprintf(
			"soft pin %s %s (reason: %s) is ahead of track %s (%s) - %s so the pin can retire",
			where, d.Pin, d.Reason, track.Prefix, track.Current, requestPhrase(key, filed))}, nil
	}

	return track.Current, []string{fmt.Sprintf(
		"soft pin %s %s is behind track %s (%s) - the register is newer; remove this pin",
		where, d.Pin, track.Prefix, track.Current)}, nil
}

func DeadPin(note string) (string, bool) {
	if !strings.HasSuffix(note, "remove this pin") {
		return "", false
	}

	fields := strings.Fields(note)
	if len(fields) < 3 || fields[0] != "soft" || fields[1] != "pin" {
		return "", false
	}

	return fields[2], true
}

func memberDirs(f config.Factory, root, language string) []string {
	var dirs []string

	for _, repo := range f.Repos {
		for _, l := range repo.Languages {
			if strings.EqualFold(l, language) {
				dirs = append(dirs, filepath.Join(root, repo.Name))

				break
			}
		}
	}

	sort.Strings(dirs)

	return dirs
}

func (c *Controller) registerDir(f config.Factory, root string) (string, error) {
	if f.Register == nil {
		return "", fmt.Errorf("%w: no register block", ErrNoRegister)
	}

	name := f.Register.Path
	if name == "" {
		name = strings.TrimSuffix(path.Base(f.Register.URL), ".git")
	}

	dir := filepath.Join(root, name)

	ok, err := c.fs.IsDir(dir)
	if err != nil {
		return "", fmt.Errorf("finding the register: %w", err)
	}

	if !ok {
		return "", fmt.Errorf("%w: %s is not checked out; run: forge-factory clone", ErrNoRegister, dir)
	}

	return dir, nil
}

func (c *Controller) track(v view, language, name string, d config.DependencySpec) (spec.Track, error) {
	prefix := d.Track
	if prefix == "" {
		var err error

		prefix, err = c.defaultTrack(v, language, name)
		if err != nil {
			return spec.Track{}, err
		}
	}

	rel := path.Join("index", language, name, prefix+".json")

	raw, found, err := v.read(rel)
	if err != nil {
		return spec.Track{}, fmt.Errorf("reading track %s: %w", rel, err)
	}

	if !found {
		if c.cacheCheckout(v.dir) {
			return spec.Track{}, unfiledError(v, language, name, ErrUnregistered)
		}

		kind := spec.Admission

		if others, lerr := v.list(path.Join("index", language, name)); lerr == nil && len(others) > 0 {
			kind = spec.OpenTrack
		}

		key, filed, ferr := c.fileRequest(v, language, name, request{
			kind: kind, track: d.Track, version: d.Pin, reason: d.Reason,
		})
		if ferr != nil {
			return spec.Track{}, ferr
		}

		return spec.Track{}, fmt.Errorf(
			"%s:%s track %q is %w at %s; %s - the register pipeline answers it, then sync again%s",
			language, name, prefix, ErrUnregistered, revLabel(v.rev), requestPhrase(key, filed), c.staleHint(v))
	}

	var track spec.Track
	if err := json.Unmarshal([]byte(raw), &track); err != nil {
		return spec.Track{}, fmt.Errorf("decoding track %s: %w", rel, err)
	}

	if !track.Outcome.Valid() {
		proof := string(track.Outcome) == "" &&
			track.Provenance != nil && *track.Provenance != ""

		if !proof {
			return spec.Track{}, fmt.Errorf(
				"track %s records %q as its outcome, which is not one this can read; "+
					"the register writes findings, clean, not-found or unreachable",
				rel, string(track.Outcome))
		}
	}

	return track, nil
}

func (c *Controller) defaultTrack(v view, language, name string) (string, error) {
	entries, err := v.list(path.Join("index", language, name))
	if err != nil {
		return "", fmt.Errorf("listing tracks of %s:%s: %w", language, name, err)
	}

	best := ""

	for _, e := range entries {
		prefix := strings.TrimSuffix(e, ".json")
		if prefix == e {
			continue
		}

		if best == "" || compareVersions(prefix, best) > 0 {
			best = prefix
		}
	}

	if best == "" {
		if c.cacheCheckout(v.dir) {
			return "", unfiledError(v, language, name, ErrUnregistered)
		}

		key, filed, ferr := c.fileRequest(v, language, name, request{kind: spec.Admission})
		if ferr != nil {
			return "", ferr
		}

		return "", fmt.Errorf(
			"%s:%s is %w at %s; %s - the register pipeline answers it, then sync again%s",
			language, name, ErrUnregistered, revLabel(v.rev), requestPhrase(key, filed), c.staleHint(v))
	}

	return best, nil
}

func revLabel(rev string) string {
	if rev == "" {
		return "the checkout"
	}

	return rev
}

type request struct {
	kind    spec.RequestType
	track   string
	version string
	reason  string
}

func (c *Controller) cacheCheckout(dir string) bool {
	gitPath := filepath.Join(dir, ".git")

	exists, err := c.fs.Exists(gitPath)
	if err != nil || !exists {
		return false
	}

	isDir, err := c.fs.IsDir(gitPath)

	return err == nil && !isDir
}

func (c *Controller) unpushedNote(ctx context.Context, v view) string {
	if v.rev != "" || c.warnedUnpushed[v.dir] || c.cacheCheckout(v.dir) {
		return ""
	}

	c.warnedUnpushed[v.dir] = true

	ahead, _, err := c.git.AheadBehind(ctx, v.dir, "origin/main")
	if err != nil || ahead == 0 {
		return ""
	}

	return fmt.Sprintf(
		"the register checkout %s is %d commit(s) ahead of origin/main - its entries are local-only until pushed, and a fresh clone will not see them",
		v.dir, ahead)
}

func (c *Controller) staleHint(v view) string {
	if err := c.git.Fetch(v.ctx, v.dir); err != nil {
		return ""
	}

	_, behind, err := c.git.AheadBehind(v.ctx, v.dir, "origin/main")
	if err != nil || behind == 0 {
		return ""
	}

	return fmt.Sprintf(
		" (this checkout is %d commit(s) behind origin/main and the admission may already be there: git pull in %s, then rerun)",
		behind, v.dir)
}

func unfiledError(v view, language, name string, cause error) error {
	where := v.url
	if where == "" {
		where = v.dir
	}

	return fmt.Errorf(
		"%s:%s is %w at %s. This register copy is a cache materialisation, so filing a request here would reach nothing: admit the package from a real checkout of %s (forge-register add %s:%s --reason \"...\", run its pipeline, push), then rerun",
		language, name, cause, revLabel(v.rev), where, language, name)
}

func (c *Controller) fileRequest(v view, language, name string, r request) (string, bool, error) {
	open, found, err := c.openRequest(v.dir, language, name)
	if err != nil || found {
		return open, false, err
	}

	now := c.now()
	requester := v.requester

	wire := spec.Request{
		Type:      r.kind,
		Package:   name,
		Ecosystem: spec.RequestEcosystem(language),
		Reason:    "filed by forge-factory sync: the workspace factory names this",
		Requester: &requester,
		CreatedAt: now,
	}

	if r.reason != "" {
		wire.Reason = r.reason
	}

	if r.track != "" {
		track := r.track
		wire.Track = &track
	}

	if r.version != "" {
		version := r.version
		wire.Version = &version
	}

	key := language + "/" + name + "/" + strconv.FormatInt(now.Unix(), 10) + "-" + string(r.kind)

	payload, err := json.Marshal(wire)
	if err != nil {
		return "", false, fmt.Errorf("encoding the request: %w", err)
	}

	full := filepath.Join(v.dir, "request", filepath.FromSlash(key)+".json")
	if err := c.fs.WriteFile(full, payload); err != nil {
		return "", false, fmt.Errorf("filing the request: %w", err)
	}

	return key, true, nil
}

func (c *Controller) openRequest(dir, language, name string) (string, bool, error) {
	pkg := language + "/" + name

	entries, err := c.fs.List(filepath.Join(dir, "request", filepath.FromSlash(pkg)))
	if err != nil {
		return "", false, fmt.Errorf("listing the requests filed for %s:%s: %w", language, name, err)
	}

	for _, entry := range entries {
		stem, isRequest := strings.CutSuffix(entry, ".json")
		if !isRequest {
			continue
		}

		answered, err := c.fs.Exists(filepath.Join(dir, "verdict", filepath.FromSlash(pkg), entry))
		if err != nil {
			return "", false, fmt.Errorf("looking for the verdict on request %s/%s: %w", pkg, stem, err)
		}

		if !answered {
			return pkg + "/" + stem, true, nil
		}
	}

	return "", false, nil
}

func requestPhrase(key string, filed bool) string {
	if filed {
		return "filed " + key
	}

	return "request " + key + " is already open"
}

func (c *Controller) graceWindow(dir string) time.Duration {
	const fallback = 30

	raw, err := c.fs.ReadFile(filepath.Join(dir, "forge-register.yaml"))
	if err != nil {
		return fallback * 24 * time.Hour
	}

	var params registerParams
	if err := yaml.Unmarshal(raw, &params); err != nil || params.Params.DeprecatedGraceDays <= 0 {
		return fallback * 24 * time.Hour
	}

	return time.Duration(params.Params.DeprecatedGraceDays) * 24 * time.Hour
}

func parseDate(s string) (time.Time, error) {
	for _, layout := range []string{"2006-01-02", time.RFC3339} {
		if t, err := time.Parse(layout, s); err == nil {
			return t, nil
		}
	}

	return time.Time{}, fmt.Errorf("not a date (want 2006-01-02 or RFC3339)")
}

func compareVersions(a, b string) int {
	ap, apre := parseVersion(a)
	bp, bpre := parseVersion(b)

	for i := 0; i < len(ap) || i < len(bp); i++ {
		av, bv := 0, 0
		if i < len(ap) {
			av = ap[i]
		}

		if i < len(bp) {
			bv = bp[i]
		}

		if av != bv {
			if av < bv {
				return -1
			}

			return 1
		}
	}

	switch {
	case apre == bpre:
		return 0
	case apre == "":
		return 1
	case bpre == "":
		return -1
	case apre < bpre:
		return -1
	}

	return 1
}

func parseVersion(s string) ([]int, string) {
	s = strings.TrimPrefix(strings.TrimSpace(s), "v")

	pre := ""
	if i := strings.IndexAny(s, "-+"); i >= 0 {
		pre = s[i+1:]
		s = s[:i]
	}

	raw := strings.Split(s, ".")
	parts := make([]int, 0, len(raw))

	for i, r := range raw {
		n, err := strconv.Atoi(r)
		if err == nil {
			parts = append(parts, n)

			continue
		}

		digits := len(r) - len(strings.TrimLeft(r, "0123456789"))
		if digits > 0 {
			n, _ := strconv.Atoi(r[:digits])
			parts = append(parts, n)
		}

		tail := strings.Join(append([]string{r[digits:]}, raw[i+1:]...), ".")
		if pre == "" {
			pre = tail
		} else {
			pre = tail + "." + pre
		}

		break
	}

	return parts, pre
}
