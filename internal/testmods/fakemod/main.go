// Command onebuilder-fake is a module for tests. Its params script it:
//
//	dir             a directory that stands for the registry: current.json is
//	                the answer to "current" (absent: no artifact); build.json,
//	                when present, is the answer to the next "build" and is
//	                removed; a published build rewrites current.json and
//	                appends "<version> <revision>" to builds.log ("<version>
//	                <revision> modified" for a modified tree)
//	fail            "exit", "garbage" or "hang": how "build" misbehaves
//	conflict_until  versions below this number are conflicts
//	log             text written to stderr during "build"
//	probe           a path relative to the build's dir; whether it exists at
//	                build time is written to <dir>/probe as "present"/"absent"
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/alekzonder/onebuilder/pkg/module"
)

type params struct {
	Dir           string `json:"dir"`
	Fail          string `json:"fail"`
	ConflictUntil string `json:"conflict_until"`
	Log           string `json:"log"`
	Probe         string `json:"probe"`
}

const schema = `{
  "type": "object",
  "additionalProperties": false,
  "properties": {
    "dir": {"type": "string"},
    "fail": {"enum": ["exit", "garbage", "hang"]},
    "conflict_until": {"type": "string"},
    "log": {"type": "string"},
    "probe": {"type": "string"}
  }
}`

func current(_ context.Context, req module.CurrentRequest) (*module.Artifact, error) {
	var p params
	if err := module.DecodeParams(req.Params, &p); err != nil {
		return nil, err
	}
	data, err := os.ReadFile(filepath.Join(p.Dir, "current.json"))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var resp module.CurrentResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, err
	}
	if resp.Error != nil {
		return nil, errors.New(resp.Error.Message)
	}
	return resp.Artifact, nil
}

func misbehave(how string) {
	switch how {
	case "exit":
		os.Exit(3)
	case "garbage":
		fmt.Println("this is not json")
		os.Exit(0)
	case "hang":
		time.Sleep(time.Hour)
	}
}

func scripted(dir string) (*module.Artifact, error, bool) {
	file := filepath.Join(dir, "build.json")
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, nil, false
	}
	_ = os.Remove(file)
	var resp module.BuildResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, err, true
	}
	if resp.Error != nil {
		if resp.Error.Conflict {
			return nil, module.Conflict(resp.Error.Message, resp.Error.NextVersion), true
		}
		return nil, errors.New(resp.Error.Message), true
	}
	return resp.Artifact, nil, true
}

func probe(p params, dir string) error {
	if p.Probe == "" {
		return nil
	}
	state := "present"
	if _, err := os.Stat(filepath.Join(dir, p.Probe)); err != nil {
		state = "absent"
	}
	return os.WriteFile(filepath.Join(p.Dir, "probe"), []byte(state), 0o644)
}

func build(_ context.Context, req module.BuildRequest, log io.Writer) (*module.Artifact, error) {
	var p params
	if err := module.DecodeParams(req.Params, &p); err != nil {
		return nil, err
	}
	if p.Log != "" {
		fmt.Fprintln(log, p.Log)
	}
	misbehave(p.Fail)
	if art, err, ok := scripted(p.Dir); ok {
		return art, err
	}
	if p.ConflictUntil != "" {
		limit, _ := strconv.Atoi(p.ConflictUntil)
		if v, _ := strconv.Atoi(req.Version); v < limit {
			return nil, module.Conflict("version "+req.Version+" already exists", "")
		}
	}
	if err := probe(p, req.Dir); err != nil {
		return nil, err
	}
	art := &module.Artifact{Version: req.Version, Revision: req.Revision, Ref: "fake:" + req.Version, Modified: req.Modified}
	data, _ := json.Marshal(module.CurrentResponse{Artifact: art})
	if err := os.WriteFile(filepath.Join(p.Dir, "current.json"), data, 0o644); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(p.Dir, "builds.log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	line := req.Version + " " + req.Revision
	if req.Modified {
		line += " modified"
	}
	fmt.Fprintln(f, line)
	return art, nil
}

func main() {
	module.Main(module.Module{
		Description: module.Description{
			Name:         "fake",
			Version:      "0.0.1",
			Description:  "A module for tests",
			ParamsSchema: json.RawMessage(schema),
		},
		Current: current,
		Build:   build,
	})
}
