package cli

import (
	"fmt"
	"io"
	"log/slog"

	"github.com/alekzonder/onebuilder/internal/config"
	"github.com/alekzonder/onebuilder/internal/logging"
)

// configs loads every config the command works on. A config that cannot be
// loaded is reported in errs and does not stop the others; err means there
// is nothing to work on at all.
func (a *app) configs() (cfgs []*config.Config, errs []error, err error) {
	files, err := config.Discover(a.configPath)
	if err != nil {
		return nil, nil, err
	}
	if len(files) == 0 {
		dir := a.configPath
		if dir == "" {
			dir = config.DefaultDir()
		}
		return nil, nil, fmt.Errorf("no config files in %s (one *.yaml file per repository; use --config <file or directory>)", dir)
	}
	if a.logLevel != "" {
		if _, err := logging.ParseLevel(a.logLevel); err != nil {
			return nil, nil, err
		}
	}
	byName := map[string]string{}
	for _, file := range files {
		cfg, err := config.Load(file)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if prev, dup := byName[cfg.Name]; dup {
			errs = append(errs, fmt.Errorf("%s: config name %q is used by %s too; names must be unique on a host", file, cfg.Name, prev))
			continue
		}
		byName[cfg.Name] = file
		if a.logLevel != "" {
			cfg.Log.Level = a.logLevel
		}
		cfgs = append(cfgs, cfg)
	}
	return cfgs, errs, nil
}

// logger opens the config's log. A log file that cannot be opened is only a
// warning: building is more important than its log. A level given with
// --log-level is also what stderr shows: whoever typed it is watching.
func (a *app) logger(cfg *config.Config) (*slog.Logger, io.Closer, error) {
	log, closer, err := logging.Setup(cfg.LogFile(), cfg.Log.Level, cfg.Log.Format, a.stderr, a.logLevel)
	if log == nil {
		return nil, nil, err
	}
	if err != nil {
		a.warn("warning: %v", err)
	}
	return log, closer, nil
}
