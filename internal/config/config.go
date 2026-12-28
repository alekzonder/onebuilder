// Package config finds and loads onebuilder configuration files: one file
// per repository.
package config

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"time"
)

// NameRE is the pattern for config and build names. Names become directory
// and file names.
var NameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9_.-]*$`)

// moduleNameRE keeps a module name from pointing outside the modules directory.
var moduleNameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)

// Replaced in tests.
var (
	euid    = os.Geteuid
	homeDir = os.UserHomeDir
)

// isSystem reports whether system directories are used: for root, and for
// a user whose home directory cannot be found.
func isSystem() (home string, system bool) {
	home, err := homeDir()
	if euid() == 0 || err != nil {
		return "", true
	}
	return home, false
}

// DefaultDir is the directory configs are read from without --config:
// /etc/onebuilder for root, $HOME/.config/onebuilder for other users.
func DefaultDir() string {
	home, system := isSystem()
	if system {
		return "/etc/onebuilder"
	}
	return filepath.Join(home, ".config", "onebuilder")
}

// DefaultModulesDir is where modules are looked for when no config says
// otherwise.
func DefaultModulesDir() string { return defaultConfig().Paths.Modules }

// Discover lists the config files to use. An empty path means DefaultDir,
// which may be missing. A directory gives its *.yaml files in name order, a
// file gives itself.
func Discover(path string) ([]string, error) {
	explicit := path != ""
	if !explicit {
		path = DefaultDir()
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(abs)
	if err != nil {
		if !explicit && os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("config %s: %w", path, err)
	}
	if !info.IsDir() {
		return []string{abs}, nil
	}
	files, err := filepath.Glob(filepath.Join(abs, "*.yaml"))
	if err != nil {
		return nil, err
	}
	sort.Strings(files)
	return files, nil
}

// StateDir is where the config keeps its lock, cache and failure memory.
func (c *Config) StateDir() string { return filepath.Join(c.Paths.State, c.Name) }

// SourceDir is where the clone lives.
func (c *Config) SourceDir() string {
	if c.Source.Dir != "" {
		return c.Source.Dir
	}
	return filepath.Join(c.StateDir(), "src")
}

// LogFile is the log file of the config.
func (c *Config) LogFile() string { return filepath.Join(c.Log.Dir, c.Name, "onebuilder.log") }

// BuildsLogDir holds one file per build attempt: the output of its tests
// and of the module.
func (c *Config) BuildsLogDir() string { return filepath.Join(c.Log.Dir, c.Name, "builds") }

// Build returns the build with the given name, or nil.
func (c *Config) Build(name string) *Build {
	for i := range c.Builds {
		if c.Builds[i].Name == name {
			return &c.Builds[i]
		}
	}
	return nil
}

// Notifies reports whether the config wants notifications about the event:
// OnStart, OnSuccess or OnFailure.
func (c *Config) Notifies(event string) bool {
	if !c.Notify.Enabled {
		return false
	}
	for _, on := range c.Notify.On {
		if on == event {
			return true
		}
	}
	return false
}

// defaultConfig returns a config with every default applied. Root gets
// system directories, other users directories under $HOME.
func defaultConfig() *Config {
	c := &Config{}
	c.Log.Level = "info"
	c.Log.Format = "text"
	c.Log.Rotate = Rotate{MaxSize: 10 << 20, Keep: 5, MaxAge: Duration(30 * 24 * time.Hour), Compress: true}
	c.Source.Ref = "main"
	c.Source.Timeout = Duration(5 * time.Minute)
	c.Report.Timeout = Duration(10 * time.Second)
	c.Notify = Notify{Enabled: true, Command: "onenotify", On: []string{OnStart, OnSuccess, OnFailure}, Tags: []string{"build"}}
	c.Defaults = Defaults{
		Timeout:      Duration(30 * time.Minute),
		TestTimeout:  Duration(30 * time.Minute),
		FailAttempts: 3,
		Version:      Version{Strategy: StrategyIncrement},
	}
	home, system := isSystem()
	if system {
		c.Log.Dir = "/var/log/onebuilder"
		c.Paths = Paths{Modules: "/usr/lib/onebuilder/modules", State: "/var/lib/onebuilder"}
		return c
	}
	state := filepath.Join(home, ".local", "state", "onebuilder")
	c.Log.Dir = filepath.Join(state, "log")
	c.Paths = Paths{Modules: filepath.Join(home, ".local", "lib", "onebuilder", "modules"), State: state}
	return c
}
