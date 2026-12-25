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

package describecontroller

import "github.com/alexandremahdhaoui/forge-factory/internal/types/runtimetypes"

type Archive struct{}

type archiveEntry struct {
	artifacts map[string]runtimetypes.Artifact
	bins      []string
	env       map[string]string
	provides  []string
	prereqs   []runtimetypes.Prerequisite
}

var archiveTable = map[string]map[string]archiveEntry{
	"jre": {
		"21.0.5+11": {
			artifacts: map[string]runtimetypes.Artifact{
				"linux/amd64": {
					URL:    "https://github.com/adoptium/temurin21-binaries/releases/download/jdk-21.0.5%2B11/OpenJDK21U-jre_x64_linux_hotspot_21.0.5_11.tar.gz",
					SHA256: "553dda64b3b1c3c16f8afe402377ffebe64fb4a1721a46ed426a91fd18185e62",
					Unpack: "tar-gz", Strip: 1,
				},
				"linux/arm64": {
					URL:    "https://github.com/adoptium/temurin21-binaries/releases/download/jdk-21.0.5%2B11/OpenJDK21U-jre_aarch64_linux_hotspot_21.0.5_11.tar.gz",
					SHA256: "e4d02c33aeaf8e1148c1c505e129a709c5bc1889e855d4fb4f001b1780db42b4",
					Unpack: "tar-gz", Strip: 1,
				},
			},
			bins:     []string{"bin/java"},
			env:      map[string]string{"JAVA_HOME": "{prefix}"},
			provides: []string{"jre"},
		},
		"21.0.13.1+2": {
			artifacts: map[string]runtimetypes.Artifact{
				"linux/amd64": {
					URL:    "https://github.com/adoptium/temurin21-binaries/releases/download/jdk-21.0.13.1%2B2/OpenJDK21U-jre_x64_linux_hotspot_21.0.13.1_2.tar.gz",
					SHA256: "18f44fab9065217f3ba61d0eef8a7b5f3c3713aa7293001b0d4ac10ede3850f0",
					Unpack: "tar-gz", Strip: 1,
				},
				"linux/arm64": {
					URL:    "https://github.com/adoptium/temurin21-binaries/releases/download/jdk-21.0.13.1%2B2/OpenJDK21U-jre_aarch64_linux_hotspot_21.0.13.1_2.tar.gz",
					SHA256: "52bc58323d9266538a6361a3cf8365fc1186dd9510d7f33f623681c4aabb7e72",
					Unpack: "tar-gz", Strip: 1,
				},
			},
			bins:     []string{"bin/java"},
			env:      map[string]string{"JAVA_HOME": "{prefix}"},
			provides: []string{"jre"},
		},
	},
	"pnpm": {
		"10.33.0": {
			artifacts: map[string]runtimetypes.Artifact{
				"linux/amd64": {
					URL:    "https://github.com/pnpm/pnpm/releases/download/v10.33.0/pnpm-linux-x64",
					SHA256: "8d4e8f7d778e8ac482022e2577011706a872542f6f6f233e795a4d9f978ea8b5",
					Unpack: "file",
					Picks:  []runtimetypes.Pick{{At: "pnpm"}},
				},
				"linux/arm64": {
					URL:    "https://github.com/pnpm/pnpm/releases/download/v10.33.0/pnpm-linux-arm64",
					SHA256: "06755ad2817548b84317d857d5c8003dc6e9e28416a3ea7467256c49ab400d48",
					Unpack: "file",
					Picks:  []runtimetypes.Pick{{At: "pnpm"}},
				},
			},
			bins: []string{"pnpm"},
		},
		"12.30.1": {
			artifacts: map[string]runtimetypes.Artifact{
				"linux/amd64": {
					URL:    "https://github.com/pnpm/pnpm/releases/download/v12.30.1/pnpm-linux-x64.tar.gz",
					SHA256: "49bb526fbc273538be733746d044ac016f20b12c74bf57dd35f5296c433ca2c2",
					Unpack: "tar-gz",
				},
				"linux/arm64": {
					URL:    "https://github.com/pnpm/pnpm/releases/download/v12.30.1/pnpm-linux-arm64.tar.gz",
					SHA256: "678a1e17b3c7e2c47222b6b0c64e461bac9aa5a392c093fe86842591a9c48322",
					Unpack: "tar-gz",
				},
			},
			bins: []string{"pnpm"},
		},
	},
	"uv": {
		"0.8.17": {
			artifacts: map[string]runtimetypes.Artifact{
				"linux/amd64": {
					URL:    "https://github.com/astral-sh/uv/releases/download/0.8.17/uv-x86_64-unknown-linux-gnu.tar.gz",
					SHA256: "920cbcaad514cc185634f6f0dcd71df5e8f4ee4456d440a22e0f8c0f142a8203",
					Unpack: "tar-gz", Strip: 1,
				},
				"linux/arm64": {
					URL:    "https://github.com/astral-sh/uv/releases/download/0.8.17/uv-aarch64-unknown-linux-gnu.tar.gz",
					SHA256: "9a20d65b110770bbaa2ee89ed76eb963d8c6a480b9ebef584ea9df2ae85b4f0f",
					Unpack: "tar-gz", Strip: 1,
				},
			},
			bins: []string{"uv", "uvx"},
		},
		"0.14.0": {
			artifacts: map[string]runtimetypes.Artifact{
				"linux/amd64": {
					URL:    "https://github.com/astral-sh/uv/releases/download/0.14.0/uv-x86_64-unknown-linux-gnu.tar.gz",
					SHA256: "5ef099434875a9c9178db4c6d058b829f9b0619aaf9258ee38dec848acc216b9",
					Unpack: "tar-gz", Strip: 1,
				},
				"linux/arm64": {
					URL:    "https://github.com/astral-sh/uv/releases/download/0.14.0/uv-aarch64-unknown-linux-gnu.tar.gz",
					SHA256: "8c02faed8eca1fba99194a9ee56c4795ff78d894bb28559cc2898257d7a88fef",
					Unpack: "tar-gz", Strip: 1,
				},
			},
			bins: []string{"uv", "uvx"},
		},
	},
	"bun": {
		"1.3.14": {
			artifacts: map[string]runtimetypes.Artifact{
				"linux/amd64": {
					URL:    "https://github.com/oven-sh/bun/releases/download/bun-v1.3.14/bun-linux-x64.zip",
					SHA256: "951ee2aee855f08595aeec6225226a298d3fea83a3dcd6465c09cbccdf7e848f",
					Unpack: "zip", Strip: 1,
				},
				"linux/arm64": {
					URL:    "https://github.com/oven-sh/bun/releases/download/bun-v1.3.14/bun-linux-aarch64.zip",
					SHA256: "a27ffb63a8310375836e0d6f668ae17fa8d8d18b88c37c821c65331973a19a3b",
					Unpack: "zip", Strip: 1,
				},
			},
			bins: []string{"bun"},
		},
		"1.5.0": {
			artifacts: map[string]runtimetypes.Artifact{
				"linux/amd64": {
					URL:    "https://github.com/oven-sh/bun/releases/download/bun-v1.5.0/bun-linux-x64.zip",
					SHA256: "a88270d43012c3dd0bf41f1977af753851c383b179c889ae1dba822c43533b8e",
					Unpack: "zip", Strip: 1,
				},
				"linux/arm64": {
					URL:    "https://github.com/oven-sh/bun/releases/download/bun-v1.5.0/bun-linux-aarch64.zip",
					SHA256: "24f0230bcb70747cf48920197a22ba4e057d67636381a3a764b6a77f7062f159",
					Unpack: "zip", Strip: 1,
				},
			},
			bins: []string{"bun"},
		},
	},
	"cargo-deny": {
		"0.20.2": {
			artifacts: map[string]runtimetypes.Artifact{
				"linux/amd64": {
					URL:    "https://github.com/EmbarkStudios/cargo-deny/releases/download/0.20.2/cargo-deny-0.20.2-x86_64-unknown-linux-musl.tar.gz",
					SHA256: "9f12ed4c49936e09b48bf862b595cde2fe64fcbd9d74dfacac6131ca824c8d5f",
					Unpack: "tar-gz", Strip: 1,
				},
				"linux/arm64": {
					URL:    "https://github.com/EmbarkStudios/cargo-deny/releases/download/0.20.2/cargo-deny-0.20.2-aarch64-unknown-linux-musl.tar.gz",
					SHA256: "995c82be0defc7a025cae49a2aa2644ce8245c9a3318fc4103907c6a285e8c7d",
					Unpack: "tar-gz", Strip: 1,
				},
			},
			bins: []string{"cargo-deny"},
		},
	},
	"openapi-generator": {
		"7.19.0": {
			artifacts: map[string]runtimetypes.Artifact{
				"any": {
					URL:    "https://repo1.maven.org/maven2/org/openapitools/openapi-generator-cli/7.19.0/openapi-generator-cli-7.19.0.jar",
					SHA256: "3d8140c691410e0004b1bb9b1e431c1293734830f30d6d5922f8e5dbf2e42e19",
					Unpack: "file",
				},
			},
			env: map[string]string{
				"OPENAPI_GENERATOR_JAR": "{prefix}/openapi-generator-cli-7.19.0.jar",
			},
			prereqs: []runtimetypes.Prerequisite{{
				Name: "jre", Reason: "a jar runs on a JVM", Verify: "java",
			}},
		},
	},
}

func (Archive) Describe(in runtimetypes.Input) (runtimetypes.Description, error) {
	versions, ok := archiveTable[in.Runtime]
	if !ok {
		return runtimetypes.Description{}, refuse(ErrVersion, in.Runtime, in.Version, in.OS, in.Arch)
	}

	entry, ok := versions[in.Version]
	if !ok {
		return runtimetypes.Description{}, refuse(ErrVersion, in.Runtime, in.Version, in.OS, in.Arch)
	}

	artifact, ok := entry.artifacts[platformKey(in.OS, in.Arch)]
	if !ok {
		artifact, ok = entry.artifacts["any"]
	}

	if !ok {
		return runtimetypes.Description{}, refuse(ErrPlatform, in.Runtime, in.Version, in.OS, in.Arch)
	}

	return runtimetypes.Description{
		Runtime:       in.Runtime,
		Version:       in.Version,
		Artifacts:     []runtimetypes.Artifact{artifact},
		Bins:          entry.bins,
		Env:           entry.env,
		Provides:      entry.provides,
		Prerequisites: entry.prereqs,
	}, nil
}
