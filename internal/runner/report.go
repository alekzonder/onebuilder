package runner

import (
	"context"
	"encoding/json"
	"time"

	"github.com/alekzonder/onebuilder/internal/runreport"
)

// reportBuild is the entry of the build in a run report: every field of
// the result but the output and the log file.
func (b BuildResult) reportBuild() runreport.Build {
	return runreport.Build{
		Config: b.Config, Build: b.Build, Module: b.Module, Status: b.Status,
		Version: b.Version, Revision: b.Revision, Ref: b.Ref, Reason: b.Reason,
		Stage: b.Stage, Error: b.Error, Attempt: b.Attempt, Attempts: b.Attempts,
		DurationMS: b.DurationMS, Modified: b.Modified, Tests: b.Tests,
	}
}

// composeReport makes the report of the run from its result.
func (x *run) composeReport(res *ConfigResult) *runreport.Report {
	src := runreport.SourceRepository
	if x.opts.From != "" {
		src = runreport.SourceDirectory
	}
	r := &runreport.Report{
		Format:      runreport.Format,
		Config:      res.Config,
		Revision:    res.Revision,
		Subject:     x.subject,
		Source:      src,
		Complete:    len(x.opts.Only) == 0,
		BuildsError: res.BuildsError,
		Builds:      []runreport.Build{},
	}
	for _, b := range res.Builds {
		r.Builds = append(r.Builds, b.reportBuild())
	}
	return r
}

// finish composes the report of the run when one is due, queues it and
// delivers what is queued. It never fails the run.
func (x *run) finish(ctx context.Context, res *ConfigResult, runErr error) {
	if x.opts.DryRun || x.cfg.Report.URL == "" {
		return
	}
	dir := x.cfg.StateDir()
	mem := runreport.Load(dir)
	switch {
	case runErr == nil && res.SourceError == "" && ctx.Err() == nil:
		x.queueReport(mem, x.composeReport(res))
	case x.published:
		// Nothing reports what this run published: the outcomes are
		// forgotten, so that the next run reports every build.
		mem.Outcomes = map[string]string{}
	case ctx.Err() != nil:
		return
	}
	if ctx.Err() == nil {
		x.deliverReports(ctx, mem)
	}
	if err := mem.Save(dir); err != nil {
		x.r.Log.Warn("cannot save the run report state", "config", x.cfg.Name, "error", err.Error())
	}
}

// queueReport remembers the outcomes of the report and queues it when it is
// due.
func (x *run) queueReport(mem *runreport.Memory, r *runreport.Report) {
	if !mem.Due(r) {
		return
	}
	body, err := json.Marshal(r)
	if err != nil {
		x.r.Log.Warn("cannot compose the run report", "config", x.cfg.Name, "error", err.Error())
		return
	}
	mem.Remember(r)
	if dropped := mem.Queue(body); dropped > 0 {
		x.r.Log.Warn("oldest undelivered run reports dropped", "config", x.cfg.Name, "dropped", dropped)
	}
}

// deliverReports sends the queued reports, oldest first, and tells about
// the first failure and the recovery once.
func (x *run) deliverReports(ctx context.Context, mem *runreport.Memory) {
	rc := x.cfg.Report
	target := runreport.Target{URL: rc.URL, TokenFile: rc.TokenFile, CAFile: rc.CAFile, Timeout: time.Duration(rc.Timeout)}
	delivered, err := mem.Flush(func(body []byte) error {
		if err := runreport.Deliver(ctx, target, body); err != nil {
			return err
		}
		var head struct {
			Revision string `json:"revision"`
		}
		_ = json.Unmarshal(body, &head)
		x.r.Log.Info("run report delivered", "config", x.cfg.Name, "revision", head.Revision)
		return nil
	})
	switch {
	case err != nil && ctx.Err() != nil:
		// Interrupted: not the receiver's fault.
	case err != nil:
		logf := x.r.Log.Info
		if mem.FailingSince == nil {
			now := x.r.now()
			mem.FailingSince = &now
			logf = x.r.Log.Warn
		}
		logf("run report not delivered", "config", x.cfg.Name, "error", err.Error(), "waiting", len(mem.Pending))
	case mem.FailingSince != nil:
		mem.FailingSince = nil
		x.r.Log.Info("run reports delivered again", "config", x.cfg.Name, "delivered", delivered)
	}
}
