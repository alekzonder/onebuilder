package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	neturl "net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/alekzonder/onebuilder/internal/plan"
	"github.com/alekzonder/onebuilder/pkg/module"
)

// Load reads one config file. Everything in the result is resolved:
// defaults applied, relative paths made absolute against the directory of
// the file, ${VAR} replaced.
func Load(file string) (*Config, error) {
	abs, err := filepath.Abs(file)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(abs)
	if err != nil {
		return nil, fmt.Errorf("cannot read config: %w", err)
	}
	cfg := defaultConfig()
	cfg.File = abs
	main := struct {
		*Config `yaml:",inline"`
		Builds  []rawBuild `yaml:"builds"`
	}{Config: cfg}
	if err := decodeStrict(data, &main); err != nil {
		return nil, fmt.Errorf("%s: %w", abs, err)
	}
	if err := cfg.validate(); err != nil {
		return nil, fmt.Errorf("%s: %w", abs, err)
	}
	cfg.resolvePaths()
	if cfg.Source.BuildsFile != "" && main.Builds != nil {
		return nil, fmt.Errorf(`%s: "builds" cannot be set together with source.builds_file: the builds are read from %s in the repository`, abs, cfg.Source.BuildsFile)
	}
	builds, err := cfg.builds(main.Builds)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", abs, err)
	}
	cfg.Builds = builds
	return cfg, nil
}

// builds resolves the builds as they are written in YAML.
func (c *Config) builds(raws []rawBuild) ([]Build, error) {
	var out []Build
	seen := map[string]bool{}
	for i := range raws {
		b, err := c.build(&raws[i])
		if err != nil {
			return nil, fmt.Errorf("build #%d: %w", i+1, err)
		}
		if seen[b.Name] {
			return nil, fmt.Errorf("duplicate build name %q", b.Name)
		}
		if b.ReleaseManifest && (i != len(raws)-1 || !b.Enabled) {
			return nil, errors.New("release_manifest requires a single enabled final build")
		}
		seen[b.Name] = true
		out = append(out, b)
	}
	if len(out) > 0 && out[len(out)-1].ReleaseManifest {
		if err := releaseImages(out); err != nil {
			return nil, fmt.Errorf("release_manifest: %w", err)
		}
	}
	return out, nil
}

// Docker expands familiar names to Docker Hub repositories. Compare those
// names for ownership while preserving the configured ref in the manifest.
func dockerRepository(image string) string {
	domain, path, found := strings.Cut(image, "/")
	switch {
	case !found, domain != "localhost" && !strings.ContainsAny(domain, ".:"):
		path = image
	case domain != "docker.io" && domain != "index.docker.io" && domain != "registry-1.docker.io":
		return image
	}
	if !strings.Contains(path, "/") {
		path = "library/" + path
	}
	return "docker.io/" + path
}

func releaseLabelsValid(version, revision string) bool {
	for _, key := range []string{version, revision} {
		switch key {
		case module.ReleaseManifestLabel, "io.onebuilder.build", "io.onebuilder.modified":
			return false
		}
	}
	return (version == "" || version != revision) && version != "org.opencontainers.image.revision" && revision != "org.opencontainers.image.version"
}

func releaseImages(builds []Build) error {
	refs := map[string]string{}
	hasService := false
	for i := range builds {
		b := &builds[i]
		var p struct {
			Image         string
			Push          *bool
			LatestTag     string `json:"latest_tag"`
			Tags          []string
			VersionLabel  string `json:"version_label"`
			RevisionLabel string `json:"revision_label"`
		}
		if b.Module != "docker" || json.Unmarshal(b.Params, &p) != nil || p.Image == "" || (p.Push != nil && !*p.Push) {
			if !b.Enabled {
				continue
			}
			return fmt.Errorf("build %q must publish a Docker image", b.Name)
		}
		// --build can explicitly select a disabled publisher.
		repo := dockerRepository(p.Image)
		if b.ReleaseManifest && (!hasService || refs[repo] != "") {
			return errors.New("the final image needs at least one preceding image and must have its own reference")
		}
		if prev := refs[repo]; prev != "" && prev != p.Image {
			return fmt.Errorf("build %q uses a different spelling of a shared image", b.Name)
		}
		refs[repo] = p.Image
		if !b.Enabled {
			continue
		}
		if !releaseLabelsValid(p.VersionLabel, p.RevisionLabel) {
			return fmt.Errorf("build %q has conflicting version or revision labels", b.Name)
		}
		if b.ReleaseManifest && p.LatestTag != "" && p.LatestTag != "latest" {
			return errors.New("the final build must publish latest")
		}
		for _, tag := range append(p.Tags, p.LatestTag) {
			if plan.ValidVersion(tag) {
				return fmt.Errorf("build %q cannot use a version number as a moving tag", b.Name)
			}
		}
		hasService = true
		b.ReleaseImage = p.Image
	}
	return nil
}

// ParseBuilds resolves the content of a builds file: a document whose only
// key is "builds". The defaults of the config apply and ${VAR} is replaced,
// as for builds written in the config itself.
func (c *Config) ParseBuilds(data []byte) ([]Build, error) {
	var doc struct {
		Builds []rawBuild `yaml:"builds"`
	}
	if err := decodeStrict(data, &doc); err != nil {
		return nil, err
	}
	// A second document would be left unread without a word.
	dec := yaml.NewDecoder(bytes.NewReader(data))
	var first, second yaml.Node
	if dec.Decode(&first) == nil && dec.Decode(&second) == nil {
		return nil, errors.New(`the file has more than one YAML document (a "---" line); write one`)
	}
	return c.builds(doc.Builds)
}

// WithBuilds is a copy of the config with these builds.
func (c *Config) WithBuilds(builds []Build) *Config {
	cp := *c
	cp.Builds = builds
	return &cp
}

func decodeStrict(data []byte, out any) error {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(out); err != nil && !errors.Is(err, io.EOF) {
		// yaml names the Go type the key was not found in; that says
		// nothing to a user.
		text := inType.ReplaceAllString(err.Error(), "field $1 not found")
		return errors.New(intoType.ReplaceAllString(text, ""))
	}
	return nil
}

var (
	inType   = regexp.MustCompile(`field (\S+) not found in type [^\n]*`)
	intoType = regexp.MustCompile(` into (struct \{[^\n]*|\S*config\.\S+)`)
)

func (c *Config) validate() error {
	switch {
	case c.Name == "":
		return errors.New(`"name" is required`)
	case !NameRE.MatchString(c.Name):
		return fmt.Errorf("invalid config name %q: use lower-case letters, digits, '_', '.', '-' and start with a letter or digit", c.Name)
	}
	switch c.Log.Level {
	case "debug", "info", "warn", "error":
	default:
		return fmt.Errorf("log.level: %q is not one of debug, info, warn, error", c.Log.Level)
	}
	if c.Log.Format != "text" && c.Log.Format != "json" {
		return fmt.Errorf("log.format: %q is not one of text, json", c.Log.Format)
	}
	if c.Source.URL == "" {
		return errors.New("source.url is required")
	}
	url, err := expandString(c.Source.URL)
	if err != nil {
		return fmt.Errorf("source.url: %w", err)
	}
	c.Source.URL = url
	if c.Source.BuildsFile != "" {
		file, err := cleanDir(c.Source.BuildsFile)
		if err != nil || file == "." {
			return fmt.Errorf("source.builds_file: %q must be the path of a file inside the repository, relative to its root", c.Source.BuildsFile)
		}
		c.Source.BuildsFile = file
	}
	switch {
	case c.Source.Ref == "":
		return errors.New("source.ref must not be empty")
	case c.Source.Timeout <= 0:
		return errors.New("source.timeout must be positive")
	case c.Notify.Command == "":
		return errors.New("notify.command must not be empty")
	case c.Defaults.Timeout <= 0:
		return errors.New("defaults.timeout must be positive")
	case c.Defaults.TestTimeout <= 0:
		return errors.New("defaults.test_timeout must be positive")
	case c.Defaults.FailAttempts < 1:
		return errors.New("defaults.fail_attempts must be at least 1")
	case c.Defaults.Version.Strategy != StrategyIncrement:
		return fmt.Errorf("defaults.version.strategy: %q is not supported (known: %s)", c.Defaults.Version.Strategy, StrategyIncrement)
	}
	for _, on := range c.Notify.On {
		if on != OnStart && on != OnSuccess && on != OnFailure {
			return fmt.Errorf("notify.on: %q is not one of %s, %s, %s", on, OnStart, OnSuccess, OnFailure)
		}
	}
	return c.validateReport()
}

// validateReport checks the report section. No error prints the URL: it may
// hold a secret.
func (c *Config) validateReport() error {
	r := &c.Report
	if r.Timeout <= 0 {
		return errors.New("report.timeout must be positive")
	}
	if r.URL == "" {
		if r.TokenFile != "" || r.CAFile != "" {
			return errors.New("report.token_file and report.ca_file need report.url")
		}
		return nil
	}
	expanded, err := expandString(r.URL)
	if err != nil {
		return fmt.Errorf("report.url: %w", err)
	}
	r.URL = expanded
	u, err := neturl.Parse(expanded)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return errors.New("report.url must be an http:// or https:// URL with a host")
	}
	if r.TokenFile != "" && u.Scheme == "http" && !isLoopbackHost(u.Hostname()) {
		return errors.New("report.token_file: the token would be sent in clear text; use https in report.url, or a loopback address")
	}
	return nil
}

func isLoopbackHost(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// resolvePaths makes relative paths relative to the config file.
func (c *Config) resolvePaths() {
	base := filepath.Dir(c.File)
	for _, p := range []*string{&c.Log.Dir, &c.Paths.Modules, &c.Paths.State, &c.Source.Dir, &c.Source.SSHKey, &c.Notify.Config, &c.Report.TokenFile, &c.Report.CAFile} {
		if *p != "" && !filepath.IsAbs(*p) {
			*p = filepath.Join(base, *p)
		}
	}
}

// cleanDir returns the build's directory in a canonical form, or an error
// when it would leave the repository.
func cleanDir(dir string) (string, error) {
	if dir == "" {
		return ".", nil
	}
	clean := filepath.ToSlash(filepath.Clean(dir))
	if filepath.IsAbs(dir) || clean == ".." || strings.HasPrefix(clean, "../") {
		return "", fmt.Errorf("dir %q must be a relative path inside the repository", dir)
	}
	return clean, nil
}

func (c *Config) build(raw *rawBuild) (Build, error) {
	b := Build{
		ReleaseManifest: raw.ReleaseManifest,
		Name:            raw.Name,
		Module:          raw.Module,
		Enabled:         true,
		Watch:           raw.Watch,
		Ignore:          raw.Ignore,
		Test:            raw.Test,
		Timeout:         time.Duration(c.Defaults.Timeout),
		TestTimeout:     time.Duration(c.Defaults.TestTimeout),
		FailAttempts:    c.Defaults.FailAttempts,
		KeepTestFiles:   raw.KeepTestFiles,
		NotifyOutput:    true,
	}
	switch {
	case b.Name == "":
		return b, errors.New(`"name" is required`)
	case !NameRE.MatchString(b.Name):
		return b, fmt.Errorf("invalid build name %q: use lower-case letters, digits, '_', '.', '-' and start with a letter or digit", b.Name)
	case b.Module == "":
		return b, fmt.Errorf(`build %q: "module" is required`, b.Name)
	case !moduleNameRE.MatchString(b.Module):
		return b, fmt.Errorf("build %q: invalid module name %q: use lower-case letters, digits, '_', '-'", b.Name, b.Module)
	}
	if err := b.override(raw); err != nil {
		return b, fmt.Errorf("build %q: %w", b.Name, err)
	}
	if err := b.expand(raw); err != nil {
		return b, fmt.Errorf("build %q: %w", b.Name, err)
	}
	return b, nil
}

// override applies what the build sets itself over the defaults.
func (b *Build) override(raw *rawBuild) error {
	if raw.Enabled != nil {
		b.Enabled = *raw.Enabled
	}
	if raw.NotifyOutput != nil {
		b.NotifyOutput = *raw.NotifyOutput
	}
	if raw.Timeout != nil {
		b.Timeout = time.Duration(*raw.Timeout)
	}
	if raw.TestTimeout != nil {
		b.TestTimeout = time.Duration(*raw.TestTimeout)
	}
	if raw.FailAttempts != nil {
		b.FailAttempts = *raw.FailAttempts
	}
	switch {
	case b.Timeout <= 0:
		return errors.New("timeout must be positive")
	case b.TestTimeout <= 0:
		return errors.New("test_timeout must be positive")
	case b.FailAttempts < 1:
		return errors.New("fail_attempts must be at least 1")
	}
	dir, err := cleanDir(raw.Dir)
	if err != nil {
		return err
	}
	b.Dir = dir
	if err := plan.Validate(b.Watch); err != nil {
		return fmt.Errorf("watch: %w", err)
	}
	if err := plan.Validate(b.Ignore); err != nil {
		return fmt.Errorf("ignore: %w", err)
	}
	return nil
}

// expand replaces ${VAR} in the build's env and params.
func (b *Build) expand(raw *rawBuild) error {
	if len(raw.Env) > 0 {
		b.Env = make(map[string]string, len(raw.Env))
		for k, v := range raw.Env {
			e, err := expandString(v)
			if err != nil {
				return fmt.Errorf("env.%s: %w", k, err)
			}
			b.Env[k] = e
		}
	}
	params := map[string]any{}
	if raw.Params != nil {
		expanded, err := expandEnv(raw.Params)
		if err != nil {
			return fmt.Errorf("params: %w", err)
		}
		params, _ = expanded.(map[string]any)
	}
	data, err := json.Marshal(params)
	if err != nil {
		return fmt.Errorf("params cannot be passed to a module: %w", err)
	}
	b.Params = data
	return nil
}

// expandEnv replaces ${VAR} in every string of v with the environment value.
func expandEnv(v any) (any, error) {
	switch x := v.(type) {
	case string:
		return expandString(x)
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, item := range x {
			e, err := expandEnv(item)
			if err != nil {
				return nil, err
			}
			out[k] = e
		}
		return out, nil
	case []any:
		out := make([]any, len(x))
		for i, item := range x {
			e, err := expandEnv(item)
			if err != nil {
				return nil, err
			}
			out[i] = e
		}
		return out, nil
	}
	return v, nil
}

// expandString replaces ${VAR} with the environment value. "$${VAR}"
// produces a literal "${VAR}"; any other "$" is left alone. An undefined
// variable is an error that names the variable and never a value.
func expandString(s string) (string, error) {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		rest := s[i:]
		switch {
		case strings.HasPrefix(rest, "$${"):
			b.WriteString("${")
			i += 2
		case strings.HasPrefix(rest, "${"):
			end := strings.IndexByte(rest, '}')
			if end < 0 {
				return "", errors.New("a value has a \"${\" without the closing \"}\"; write \"$${\" for a literal \"${\"")
			}
			name := rest[2:end]
			val, ok := os.LookupEnv(name)
			if !ok {
				return "", fmt.Errorf("environment variable %s is not set (used as ${%s})", name, name)
			}
			b.WriteString(val)
			i += end
		default:
			b.WriteByte(s[i])
		}
	}
	return b.String(), nil
}
