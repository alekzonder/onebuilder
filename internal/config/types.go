package config

import (
	"encoding/json"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/alekzonder/onebuilder/internal/units"
)

// Size is a number of bytes written in config as "10MB".
type Size int64

// UnmarshalYAML parses a size literal.
func (s *Size) UnmarshalYAML(n *yaml.Node) error {
	v, err := units.ParseBytes(n.Value)
	if err != nil {
		return err
	}
	*s = Size(v)
	return nil
}

// Duration is a time span written in config as "30s", "1h" or "7d".
type Duration time.Duration

// UnmarshalYAML parses a duration literal.
func (d *Duration) UnmarshalYAML(n *yaml.Node) error {
	v, err := units.ParseDuration(n.Value)
	if err != nil {
		return err
	}
	*d = Duration(v * float64(time.Second))
	return nil
}

// Rotate holds the log rotation rules used by "onebuilder logrotate".
type Rotate struct {
	MaxSize  Size     `yaml:"max_size"`
	Keep     int      `yaml:"keep"`
	MaxAge   Duration `yaml:"max_age"`
	Compress bool     `yaml:"compress"`
}

// Log configures logging.
type Log struct {
	Level  string `yaml:"level"`
	Dir    string `yaml:"dir"`
	Format string `yaml:"format"`
	Rotate Rotate `yaml:"rotate"`
}

// Paths holds the directories used by onebuilder.
type Paths struct {
	Modules string `yaml:"modules"`
	State   string `yaml:"state"`
}

// Source is the repository a config builds from.
type Source struct {
	// URL may hold a secret: it is never logged or printed in full.
	URL     string   `yaml:"url"`
	Ref     string   `yaml:"ref"`
	Dir     string   `yaml:"dir"`
	SSHKey  string   `yaml:"ssh_key"`
	Timeout Duration `yaml:"timeout"`
	// BuildsFile is the path, relative to the root of the repository, of
	// the file the builds are read from; empty: the builds are in the
	// config itself.
	BuildsFile string `yaml:"builds_file"`
}

// Report configures where the report of a run is sent.
type Report struct {
	// URL may hold a secret: it is never logged or printed.
	URL       string   `yaml:"url"`
	TokenFile string   `yaml:"token_file"`
	CAFile    string   `yaml:"ca_file"`
	Timeout   Duration `yaml:"timeout"`
}

// The events a config can notify about.
const (
	OnStart   = "start"
	OnSuccess = "success"
	OnFailure = "failure"
)

// Notify configures notifications through onenotify.
type Notify struct {
	Enabled  bool     `yaml:"enabled"`
	Command  string   `yaml:"command"`
	Config   string   `yaml:"config"`
	On       []string `yaml:"on"`
	Channels []string `yaml:"channels"`
	Tags     []string `yaml:"tags"`
}

// StrategyIncrement is the only version strategy: the last version plus one.
const StrategyIncrement = "increment"

// Version configures how versions are numbered.
type Version struct {
	Strategy string `yaml:"strategy"`
}

// Defaults are applied to builds that do not set the value themselves.
type Defaults struct {
	Timeout      Duration `yaml:"timeout"`
	TestTimeout  Duration `yaml:"test_timeout"`
	FailAttempts int      `yaml:"fail_attempts"`
	Version      Version  `yaml:"version"`
}

// Config is one loaded config file: a repository and its builds.
type Config struct {
	// File is the absolute path of the file the config was loaded from.
	File     string   `yaml:"-"`
	Name     string   `yaml:"name"`
	Log      Log      `yaml:"log"`
	Paths    Paths    `yaml:"paths"`
	Source   Source   `yaml:"source"`
	Notify   Notify   `yaml:"notify"`
	Report   Report   `yaml:"report"`
	Defaults Defaults `yaml:"defaults"`
	Builds   []Build  `yaml:"-"`
}

// Build is one artifact built from the repository, with everything resolved:
// defaults applied, ${VAR} replaced.
type Build struct {
	ReleaseManifest bool
	// ReleaseImage is the untagged Docker image of a release participant.
	ReleaseImage string
	Name         string
	Module       string
	Enabled      bool
	// Dir is the working directory of tests and of the build, relative to
	// the root of the repository; "." is the root.
	Dir string
	// Watch and Ignore are patterns of paths relative to the root.
	Watch  []string
	Ignore []string
	// Test is run by "sh -c" in Dir before the build; empty: no tests.
	Test string
	// Env is added to the environment of the tests and of the module. It
	// may hold secrets.
	Env           map[string]string
	Timeout       time.Duration
	TestTimeout   time.Duration
	FailAttempts  int
	KeepTestFiles bool
	NotifyOutput  bool
	// Params is the module input as JSON. It may hold secrets: never log
	// or print it.
	Params json.RawMessage
}

// rawBuild mirrors the YAML shape of a build.
type rawBuild struct {
	ReleaseManifest bool              `yaml:"release_manifest"`
	Name            string            `yaml:"name"`
	Module          string            `yaml:"module"`
	Enabled         *bool             `yaml:"enabled"`
	Dir             string            `yaml:"dir"`
	Watch           []string          `yaml:"watch"`
	Ignore          []string          `yaml:"ignore"`
	Test            string            `yaml:"test"`
	Env             map[string]string `yaml:"env"`
	Timeout         *Duration         `yaml:"timeout"`
	TestTimeout     *Duration         `yaml:"test_timeout"`
	FailAttempts    *int              `yaml:"fail_attempts"`
	KeepTestFiles   bool              `yaml:"keep_test_files"`
	NotifyOutput    *bool             `yaml:"notify_output"`
	Params          map[string]any    `yaml:"params"`
}
