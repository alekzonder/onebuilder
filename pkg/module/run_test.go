package module

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
)

func testModule() Module {
	return Module{
		Description: Description{Name: "t", Version: "0.1.0"},
		Current: func(context.Context, CurrentRequest) (*Artifact, error) {
			return nil, nil
		},
		Build: func(_ context.Context, req BuildRequest, log io.Writer) (*Artifact, error) {
			fmt.Fprintln(log, "building")
			return &Artifact{Version: req.Version, Revision: req.Revision, Ref: "x:" + req.Version}, nil
		},
	}
}

func run(t *testing.T, m Module, stdin string, args ...string) (int, string, string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code := Run(m, args, strings.NewReader(stdin), &out, &errOut)
	return code, out.String(), errOut.String()
}

func TestDescribe(t *testing.T) {
	code, out, _ := run(t, testModule(), "", "describe")
	var d Description
	if err := json.Unmarshal([]byte(out), &d); err != nil {
		t.Fatal(err)
	}
	if code != 0 || d.Protocol != 1 || d.Name != "t" {
		t.Fatalf("code %d, description %+v", code, d)
	}
}

func TestCurrentNone(t *testing.T) {
	code, out, _ := run(t, testModule(), `{"protocol":1}`, "current")
	if code != 0 || strings.TrimSpace(out) != `{"artifact":null,"error":null}` {
		t.Fatalf("code %d, out %s", code, out)
	}
}

func TestCurrentError(t *testing.T) {
	m := testModule()
	m.Current = func(context.Context, CurrentRequest) (*Artifact, error) {
		return nil, errors.New("registry is down")
	}
	code, out, _ := run(t, m, `{"protocol":1}`, "current")
	var r CurrentResponse
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Fatal(err)
	}
	if code != 0 || r.Artifact != nil || r.Error == nil || r.Error.Message != "registry is down" {
		t.Fatalf("code %d, out %s", code, out)
	}
}

func TestBuildPublished(t *testing.T) {
	code, out, errOut := run(t, testModule(), `{"protocol":1,"version":"13","revision":"abc"}`, "build")
	var r BuildResponse
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if code != 0 || !r.Published || r.Error != nil || r.Artifact == nil || r.Artifact.Version != "13" || r.Artifact.Revision != "abc" {
		t.Fatalf("code %d, out %s", code, out)
	}
	if errOut != "building\n" || strings.Contains(out, "building") {
		t.Fatalf("log must go to stderr only: stderr %q stdout %q", errOut, out)
	}
}

func TestBuildConflict(t *testing.T) {
	m := testModule()
	m.Build = func(context.Context, BuildRequest, io.Writer) (*Artifact, error) {
		return nil, Conflict("tag 13 already exists", "57")
	}
	_, out, _ := run(t, m, `{"protocol":1,"version":"13"}`, "build")
	var r BuildResponse
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Fatal(err)
	}
	if r.Published || r.Error == nil || !r.Error.Conflict || r.Error.NextVersion != "57" || r.Error.Message != "tag 13 already exists" {
		t.Fatalf("out %s", out)
	}
}

func TestBuildTimeout(t *testing.T) {
	m := testModule()
	m.Build = func(ctx context.Context, _ BuildRequest, _ io.Writer) (*Artifact, error) {
		<-ctx.Done()
		return nil, fmt.Errorf("docker build: %w", ctx.Err())
	}
	code, out, _ := run(t, m, `{"protocol":1,"version":"1","timeout_ms":50}`, "build")
	var r BuildResponse
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Fatal(err)
	}
	if code != 0 || r.Published || r.Error == nil || !strings.Contains(r.Error.Message, "deadline exceeded") {
		t.Fatalf("code %d out %s", code, out)
	}
}

func TestBadInvocation(t *testing.T) {
	cases := []struct {
		name  string
		stdin string
		args  []string
	}{
		{"no args", "", nil},
		{"unknown", "", []string{"frobnicate"}},
		{"bad json current", "{", []string{"current"}},
		{"bad json build", "nope", []string{"build"}},
		{"wrong protocol", `{"protocol":99}`, []string{"build"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			code, out, errOut := run(t, testModule(), c.stdin, c.args...)
			if code != 2 || out != "" || errOut == "" {
				t.Fatalf("code %d stdout %q stderr %q", code, out, errOut)
			}
		})
	}
}

func TestDecodeParamsStrict(t *testing.T) {
	var p struct {
		A string `json:"a"`
	}
	if err := DecodeParams(json.RawMessage(`{"a":"x"}`), &p); err != nil || p.A != "x" {
		t.Fatalf("%v %+v", err, p)
	}
	if err := DecodeParams(json.RawMessage(`{"b":1}`), &p); err == nil {
		t.Fatal("unknown key must be an error")
	}
}

func TestBuildPassesModified(t *testing.T) {
	m := testModule()
	var got bool
	m.Build = func(_ context.Context, req BuildRequest, _ io.Writer) (*Artifact, error) {
		got = req.Modified
		return &Artifact{Version: req.Version, Modified: req.Modified}, nil
	}
	_, out, _ := run(t, m, `{"protocol":1,"version":"3","modified":true}`, "build")
	if !got || !strings.Contains(out, `"modified":true`) {
		t.Fatalf("modified reaches the handler and the answer: %v %s", got, out)
	}
	_, out, _ = run(t, m, `{"protocol":1,"version":"3"}`, "build")
	if strings.Contains(out, "modified") {
		t.Fatalf("false is left out: %s", out)
	}
}
