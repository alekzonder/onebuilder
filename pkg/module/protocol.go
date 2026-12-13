// Package module is the SDK for onebuilder build modules.
//
// A module is a standalone executable named onebuilder-<name>. It knows one
// kind of artifact: onebuilder asks it what is published now ("current") and
// tells it to build and publish one version ("build"), exchanging JSON over
// stdin/stdout. A module never decides whether to build, keeps no state and
// sends no notifications: onebuilder does all of that.
package module

import "encoding/json"

// ProtocolVersion is the version of the JSON protocol implemented by this SDK.
const ProtocolVersion = 1

// ReleaseManifestLabel names the Docker label reserved for release manifests.
const ReleaseManifestLabel = "io.onebuilder.release.v1"

// Description is the answer to "onebuilder-<name> describe".
type Description struct {
	ReleaseManifest bool            `json:"release_manifest,omitempty"`
	Protocol        int             `json:"protocol"`
	Name            string          `json:"name"`
	Version         string          `json:"version"`
	Description     string          `json:"description"`
	ParamsSchema    json.RawMessage `json:"params_schema,omitempty"`
}

// Artifact is one published version of what a build produces.
type Artifact struct {
	ReleaseManifest string `json:"release_manifest,omitempty"`
	// Version is the version the artifact carries; empty when an artifact
	// exists but says nothing about its version.
	Version string `json:"version"`
	// Revision is the full id of the commit the artifact was built from.
	Revision string `json:"revision,omitempty"`
	// Ref names the artifact for a person: an image reference, a file.
	Ref    string `json:"ref,omitempty"`
	Digest string `json:"digest,omitempty"`
	// Modified means the artifact was built from a tree with uncommitted
	// changes: Revision is the commit the tree started from.
	Modified bool `json:"modified,omitempty"`
}

// Error reports that a module could not answer or did not publish.
type Error struct {
	// Message is one line, without secrets.
	Message string `json:"message"`
	// Conflict means the requested version already exists and nothing was
	// published.
	Conflict bool `json:"conflict,omitempty"`
	// NextVersion is an optional hint with a conflict: the first version
	// the module found free.
	NextVersion string `json:"next_version,omitempty"`
}

// CurrentRequest is sent on stdin of "onebuilder-<name> current".
type CurrentRequest struct {
	VerifyDigest bool `json:"verify_digest,omitempty"`
	Protocol     int  `json:"protocol"`
	// Config and Build name the build, for the module's own diagnostics.
	Config string `json:"config"`
	Build  string `json:"build"`
	// Params is the build's "params", already validated against the
	// module's schema.
	Params json.RawMessage `json:"params"`
	// Dir is the build's working directory and SourceDir the root of the
	// clone. Neither is checked out when "current" is called: they may hold
	// another commit or not exist yet.
	Dir       string `json:"dir"`
	SourceDir string `json:"source_dir"`
	TimeoutMS int64  `json:"timeout_ms"`
}

// CurrentResponse is written to stdout by "onebuilder-<name> current".
type CurrentResponse struct {
	// Artifact is the last published artifact; nil when there is none yet.
	Artifact *Artifact `json:"artifact"`
	// Error means the module could not find out. It is not "no artifact".
	Error *Error `json:"error"`
}

// BuildRequest is sent on stdin of "onebuilder-<name> build".
type BuildRequest struct {
	ReleaseManifest string          `json:"release_manifest,omitempty"`
	VerifyDigest    bool            `json:"verify_digest,omitempty"`
	Protocol        int             `json:"protocol"`
	Config          string          `json:"config"`
	Build           string          `json:"build"`
	Params          json.RawMessage `json:"params"`
	// Version is the version to publish, exactly.
	Version string `json:"version"`
	// Revision is the full id of the commit checked out in SourceDir.
	Revision  string `json:"revision"`
	SourceDir string `json:"source_dir"`
	// Dir is the build's working directory inside SourceDir.
	Dir       string `json:"dir"`
	TimeoutMS int64  `json:"timeout_ms"`
	// Modified asks to build the tree as a modified one: it holds
	// uncommitted changes on top of Revision. The module records it in the
	// artifact and reports it from "current".
	Modified bool `json:"modified,omitempty"`
}

// BuildResponse is written to stdout by "onebuilder-<name> build".
type BuildResponse struct {
	Published bool      `json:"published"`
	Artifact  *Artifact `json:"artifact"`
	Error     *Error    `json:"error"`
}
