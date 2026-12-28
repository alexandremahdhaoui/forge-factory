# The tooling distribution

How a workspace gets its toolchain binaries: proven, pinned, verified, and
the same way everywhere - a laptop, a CI runner, an airgapped mirror.

## The model in one sentence

The register's internal track is the version authority; the pipeline
packages **one aggregated release per revision** (every cross-built binary
plus `index.json` pinning each binary's measured sha256); `forge-factory
sync` consumes it into a content-addressed store; and one shared precedence
rule decides every exec - never `@latest`.

## The store

```
~/.cache/forge/store/            (FORGE_STORE_DIR overrides)
  blobs/sha256/<hex>             immutable binaries, written once
  rev/<revision>/<os>-<arch>/bin symlinks into blobs, one view per revision
  rev/<revision>/index.json      the index that produced the view
  tools/<module>@<version>/<os>-<arch>-<go version>/<name>
                                 symlink into blobs, one per tool that sync compiled
```

The name of a compiled tool carries the version of Go of the workspace, for
example `linux-amd64-go1.27.5`. `sync` compiles the tool with this version of
Go. A workspace that moves to another version of Go gets the tool compiled
again, and the older tool stays in the store.

Per workspace, sync links `<root>/.forge/bin` to the pinned view and keeps
one managed line in every member's `.envrc` putting it first on PATH. Two
workspaces on different revisions coexist; `~/go/bin` is never touched, so
nothing the store does can conflict with what a user installed - the pinned
view simply outranks it.

## Producing a distribution

A substage naming forge-ci's `ci-artifact-release` runs in a stage after the
one that built, so it publishes what the stages before it proved:

- every member is tagged with the next semver at the revision's sha, less
  whatever the engine's `ignoreRepos` names;
- ONE release under that same version is created in the engine's `repo`,
  carrying every binary the runs built (plus `spec.assets` globs - the
  door for cross-built files) and `index.json`;
- every digest in the index is measured on the actual uploaded bytes;
- an engine without a program for a platform stays in the index with its
  address, and `sync` provisions only the programs for its own platform.

Members cross-build through their `build-artifacts` test stage:
`CGO_ENABLED=0`, `-trimpath -ldflags "-s -w"`, linux amd64+arm64, named by
the `<name>_<os>_<arch>` travel convention. The pipeline hands every target
`FORGE_CI_REVISION`, which the script stamps into the binaries - a released
binary knows the distribution it shipped with.

## Consuming one

```sh
forge-factory sync --tooling-from <dir-or-url>     # explicit
FORGE_DIST_MIRROR=<dir-or-url> forge-factory sync  # environment form
```

The source is anywhere the release's assets are reachable: the release's
own download URL
(`https://github.com/<owner>/<repo>/releases/latest/download`), a directory
someone copied them into, or an internal mirror. The pipeline signs
`index.json` with an ML-DSA-65 key. No known method lets a quantum computer
forge such a signature. Older releases have a signature with an Ed25519 key.
forge-factory checks the signature `index.json.sig` with the public keys of
forge and refuses a source without a correct signature. Only a release after
v0.59.0 has a signature, so an older release does not work as a source. The
signature proves the author and not the age of a release. Your source therefore
decides which signed release you get, and `sync` accepts an older one too.
Every byte is verified against the index before it lands; a tampered asset
fails the whole apply with nothing written. A warm store downloads nothing.

## Airgap

There is no bundle format because the release IS the bundle: mirror its
assets (`index.json`, its signatures and the binaries) to a directory by any means - a proxy, a
USB stick - and point `--tooling-from` at it. Identical verification,
identical store, zero network.

## CI

Today a workspace's `toolchainScript` compiles the toolchain from the
checkout and puts `$HOME/go/bin` on `$GITHUB_PATH`. That is what
`golden-register/forge-ci.yaml` does and what every rendered workflow runs.

Once a factory publishes an aggregated dist release, the same step becomes
a consumption of prebuilt, digest-verified binaries:

```sh
export FORGE_DIST_MIRROR=https://github.com/<owner>/<factory>/releases/latest/download
forge-factory sync --config ../forge-factory.yaml --root ..
echo "$(cd .. && pwd)/.forge/bin" >> "$GITHUB_PATH"
```

with `actions/cache` on `~/.cache/forge/store` so a warm runner installs
the toolchain without compiling or downloading anything, and a seed of
exactly one pinned binary: `go run …/forge-factory@<proven sha>`. The
consuming half is built and tested; nothing renders that step yet, and
`FORGE_DIST_MIRROR` has no producer. `golden-register/forge-ci.yaml`
carries the block commented out, waiting on the release-artifacts substage
being activated in forge-self-factory's pipeline.

Until then this section describes a destination, not the current step.

## Resolution precedence

Everywhere the toolchain execs a companion (forge <-> forge-factory,
forge-ci's engines), one rule applies, canonical in forge's
`pkg/toolresolver`:

1. an explicit user override,
2. the workspace checkout - dev always wins,
3. the pinned store view,
4. PATH - only when nothing pins,
5. `go run module@pinnedVersion` - never `@latest`.

An engine is a program that a tool of the toolchain starts to do one task.
Every tool finds its engines with forge's package `pkg/enginestart`. The page
`docs/user/engine-registry.md` of forge explains the order of the search. A
released version of an engine always comes from the signed registry. A program
on PATH starts only when the calling tool belongs to no release and the program
comes from the same commit.

`sync` writes the engines of every member into `.forge/engines.yaml`, so
`forge://<name>` works in every member. `forge.yaml` and `forge-dev.yaml` of a
member declare its engines, and nobody writes a list by hand.

## The toolchain section

Third-party generators and linters - or a user's own engines - join the
same store through `forge-factory.yaml`:

```yaml
toolchain:
  binaries:
    - name: mockery
      module: github.com/vektra/mockery/v3
      track: go:github.com/vektra/mockery/v3   # register-governed
    - name: my-engine
      module: github.com/me/my-engines/cmd/my-engine
      version: v1.4.0                           # literal pin, register-less
```

Exactly one of `track` | `version` pins each entry: a track resolves from
the register's index under the same advisory and deprecation rules as
every dependency (a missing package files an admission request), a literal
version serves a workspace without a register. sync builds each pinned
(module, version) once for each version of Go - `go install` into the store,
content-addressed like a distributed binary - links it into `.forge/bin`, and
reuses it until the workspace moves to another version of Go. This is the one governed place tool versions live, instead
of an env var here and a code default there.
