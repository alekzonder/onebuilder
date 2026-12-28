package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func write(t *testing.T, body string) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "app.yaml")
	if err := os.WriteFile(file, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return file
}

const minimal = `
name: app
source: { url: /srv/git/app.git }
builds:
  - name: api
    module: docker
    dir: services/api
    params: { image: example.com/api }
`

func asUser(t *testing.T, uid int, home string) {
	t.Helper()
	oldUID, oldHome := euid, homeDir
	euid = func() int { return uid }
	homeDir = func() (string, error) { return home, nil }
	t.Cleanup(func() { euid, homeDir = oldUID, oldHome })
}

func TestLoadDefaultsRoot(t *testing.T) {
	asUser(t, 0, "/root")
	cfg, err := Load(write(t, minimal))
	if err != nil {
		t.Fatal(err)
	}
	checks := map[string]string{
		cfg.Paths.Modules:  "/usr/lib/onebuilder/modules",
		cfg.Paths.State:    "/var/lib/onebuilder",
		cfg.StateDir():     "/var/lib/onebuilder/app",
		cfg.SourceDir():    "/var/lib/onebuilder/app/src",
		cfg.LogFile():      "/var/log/onebuilder/app/onebuilder.log",
		cfg.BuildsLogDir(): "/var/log/onebuilder/app/builds",
		DefaultDir():       "/etc/onebuilder",
	}
	for got, want := range checks {
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
	if cfg.Source.Ref != "main" || time.Duration(cfg.Source.Timeout) != 5*time.Minute {
		t.Errorf("source defaults: %+v", cfg.Source)
	}
	n := cfg.Notify
	if !n.Enabled || n.Command != "onenotify" || !reflect.DeepEqual(n.On, []string{"start", "success", "failure"}) || !reflect.DeepEqual(n.Tags, []string{"build"}) {
		t.Errorf("notify defaults: %+v", n)
	}
	if !cfg.Notifies("success") || !cfg.Notifies("failure") {
		t.Error("notifies about build outcomes by default")
	}
}

func TestLoadDefaultsUser(t *testing.T) {
	asUser(t, 1000, "/home/u")
	cfg, err := Load(write(t, minimal))
	if err != nil {
		t.Fatal(err)
	}
	checks := map[string]string{
		cfg.Paths.Modules: "/home/u/.local/lib/onebuilder/modules",
		cfg.Paths.State:   "/home/u/.local/state/onebuilder",
		cfg.LogFile():     "/home/u/.local/state/onebuilder/log/app/onebuilder.log",
		DefaultDir():      "/home/u/.config/onebuilder",
	}
	for got, want := range checks {
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}

func TestBuildInheritsDefaults(t *testing.T) {
	cfg, err := Load(write(t, minimal))
	if err != nil {
		t.Fatal(err)
	}
	b := cfg.Build("api")
	if b == nil {
		t.Fatal("no build api")
	}
	if !b.Enabled || b.Timeout != 30*time.Minute || b.TestTimeout != 30*time.Minute || b.FailAttempts != 3 || b.KeepTestFiles || !b.NotifyOutput {
		t.Errorf("build defaults: %+v", b)
	}
	if cfg.Build("nope") != nil {
		t.Error("unknown build must be nil")
	}
}

func TestNoWatchDefault(t *testing.T) {
	cfg, err := Load(write(t, minimal+`
  - name: all
    module: docker
`))
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.Build("api").Watch; len(got) != 0 {
		t.Errorf("watch of api = %v, want none: a build without watch runs on every commit", got)
	}
	if all := cfg.Build("all"); all.Dir != "." || len(all.Watch) != 0 {
		t.Errorf("build all: dir %q watch %v", all.Dir, all.Watch)
	}
}

const inRepo = `
name: app
source: { url: /srv/git/app.git, builds_file: %s }
defaults: { fail_attempts: 7 }
`

func TestBuildsFile(t *testing.T) {
	cfg, err := Load(write(t, fmt.Sprintf(inRepo, "./ci/../.onebuilder.yaml")))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Source.BuildsFile != ".onebuilder.yaml" || len(cfg.Builds) != 0 {
		t.Errorf("builds_file %q, builds %v", cfg.Source.BuildsFile, cfg.Builds)
	}
}

func TestBuildsFileErrors(t *testing.T) {
	for _, file := range []string{"/abs.yaml", "../x.yaml", "."} {
		if _, err := Load(write(t, fmt.Sprintf(inRepo, file))); err == nil || !strings.Contains(err.Error(), "source.builds_file") {
			t.Errorf("builds_file %q: error = %v", file, err)
		}
	}
	for _, builds := range []string{"builds: []\n", "builds:\n  - { name: api, module: docker }\n"} {
		_, err := Load(write(t, fmt.Sprintf(inRepo, "b.yaml")+builds))
		if err == nil || !strings.Contains(err.Error(), "cannot be set together with source.builds_file") {
			t.Errorf("%q: error = %v", builds, err)
		}
	}
}

func TestParseBuilds(t *testing.T) {
	cfg, err := Load(write(t, fmt.Sprintf(inRepo, "b.yaml")))
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("REGISTRY", "example.com")
	builds, err := cfg.ParseBuilds([]byte(`
builds:
  - name: api
    module: docker
    params: { image: "${REGISTRY}/api" }
  - name: worker
    module: docker
    fail_attempts: 2
`))
	if err != nil {
		t.Fatal(err)
	}
	if len(builds) != 2 || builds[0].FailAttempts != 7 || builds[1].FailAttempts != 2 {
		t.Fatalf("builds = %+v", builds)
	}
	if string(builds[0].Params) != `{"image":"example.com/api"}` {
		t.Errorf("params = %s", builds[0].Params)
	}
	with := cfg.WithBuilds(builds)
	if with.Build("worker") == nil || len(cfg.Builds) != 0 || with.Name != "app" {
		t.Error("WithBuilds must copy the config and leave the original alone")
	}
	for _, empty := range []string{"", "# nothing\n", "builds: []\n"} {
		if got, err := cfg.ParseBuilds([]byte(empty)); err != nil || len(got) != 0 {
			t.Errorf("%q: builds %v, error %v", empty, got, err)
		}
	}
	for body, want := range map[string]string{
		"name: x\n": "field name not found",
		"builds:\n  - { name: a, module: m }\n  - { name: a, module: m }\n":       `duplicate build name "a"`,
		"builds:\n  - { name: a }\n":                                              `"module" is required`,
		"builds:\n  - { name: a, module: m, params: { x: \"${NOPE_UNSET}\" } }\n": "NOPE_UNSET",
		"builds: [\n": "yaml",
	} {
		if _, err := cfg.ParseBuilds([]byte(body)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: error = %v, want %q", body, err, want)
		}
	}
}

func TestLoadFull(t *testing.T) {
	asUser(t, 0, "/root")
	cfg, err := Load(filepath.Join("..", "..", "examples", "myapp.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Name != "myapp" || cfg.Source.URL != "git@github.com:me/myapp.git" || len(cfg.Builds) != 2 {
		t.Fatalf("cfg %+v", cfg)
	}
	if cfg.Log.Rotate.Keep != 5 || time.Duration(cfg.Log.Rotate.MaxAge) != 30*24*time.Hour || int64(cfg.Log.Rotate.MaxSize) != 10<<20 {
		t.Errorf("rotate %+v", cfg.Log.Rotate)
	}
	api := cfg.Build("api")
	if api.Test != "make test" || api.Env["GOFLAGS"] != "-mod=vendor" || api.Timeout != 20*time.Minute || api.TestTimeout != 10*time.Minute {
		t.Errorf("api %+v", api)
	}
	if !reflect.DeepEqual(api.Watch, []string{"services/api/", "libs/common/"}) || !reflect.DeepEqual(api.Ignore, []string{"**/*.md"}) {
		t.Errorf("api watch %v ignore %v", api.Watch, api.Ignore)
	}
	var p map[string]any
	if err := json.Unmarshal(cfg.Build("worker").Params, &p); err != nil {
		t.Fatal(err)
	}
	if p["image"] != "registry.example.com/myapp/worker" || p["build_args"].(map[string]any)["GO_VERSION"] != "1.26" {
		t.Errorf("worker params %v", p)
	}
}

func TestRelativePathsAgainstConfigDir(t *testing.T) {
	file := write(t, minimal+`
paths: { state: state, modules: mods }
log: { dir: logs }
`)
	cfg, err := Load(file)
	if err != nil {
		t.Fatal(err)
	}
	base := filepath.Dir(file)
	if cfg.Paths.State != filepath.Join(base, "state") || cfg.Paths.Modules != filepath.Join(base, "mods") || cfg.Log.Dir != filepath.Join(base, "logs") {
		t.Errorf("paths %+v log %q", cfg.Paths, cfg.Log.Dir)
	}
}

func TestSourceDirExplicit(t *testing.T) {
	cfg, err := Load(write(t, strings.Replace(minimal, "url: /srv/git/app.git", "url: /srv/git/app.git, dir: /srv/build/app", 1)))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.SourceDir() != "/srv/build/app" {
		t.Errorf("SourceDir = %q", cfg.SourceDir())
	}
}

func TestExpandEnv(t *testing.T) {
	t.Setenv("OB_REGISTRY", "reg.example.com")
	t.Setenv("OB_TOKEN", "s3cr3t")
	cfg, err := Load(write(t, `
name: app
source: { url: "https://x:${OB_TOKEN}@git.example.com/app.git" }
builds:
  - name: api
    module: docker
    env: { TOKEN: "${OB_TOKEN}", LITERAL: "$${HOME}" }
    params: { image: "${OB_REGISTRY}/api", build_args: { A: "${OB_TOKEN}" } }
`))
	if err != nil {
		t.Fatal(err)
	}
	b := cfg.Build("api")
	if cfg.Source.URL != "https://x:s3cr3t@git.example.com/app.git" || b.Env["TOKEN"] != "s3cr3t" || b.Env["LITERAL"] != "${HOME}" {
		t.Errorf("url %q env %v", cfg.Source.URL, b.Env)
	}
	if !strings.Contains(string(b.Params), `"reg.example.com/api"`) || !strings.Contains(string(b.Params), `"A":"s3cr3t"`) {
		t.Errorf("params %s", b.Params)
	}
}

func TestNotifiesStart(t *testing.T) {
	for _, tc := range []struct {
		config string
		want   bool
	}{
		{"", true},
		{"notify: { on: [start] }\n", true},
		{"notify: { on: [success, failure] }\n", false},
	} {
		cfg, err := Load(write(t, minimal+tc.config))
		if err != nil {
			t.Fatal(err)
		}
		if cfg.Notifies("start") != tc.want {
			t.Errorf("notify.on = %v, want start enabled: %t", cfg.Notify.On, tc.want)
		}
	}
}

func TestNotifiesOff(t *testing.T) {
	cfg, err := Load(write(t, minimal+"notify: { on: [failure] }\n"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Notifies("success") || !cfg.Notifies("failure") {
		t.Error("only failure is on")
	}
	cfg, err = Load(write(t, minimal+"notify: { enabled: false }\n"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Notifies("failure") {
		t.Error("disabled notifies about nothing")
	}
}

func TestInvalid(t *testing.T) {
	build := func(extra string) string {
		return "name: app\nsource: { url: u }\nbuilds:\n  - name: api\n    module: docker\n" + extra
	}
	cases := []struct{ name, body, want string }{
		{"no name", "source: { url: u }\n", `"name" is required`},
		{"bad name", "name: My App\nsource: { url: u }\n", "invalid config name"},
		{"no url", "name: app\n", "source.url is required"},
		{"build no name", "name: app\nsource: { url: u }\nbuilds:\n  - module: docker\n", `"name" is required`},
		{"build bad name", "name: app\nsource: { url: u }\nbuilds:\n  - name: A/b\n    module: docker\n", "invalid build name"},
		{"build no module", "name: app\nsource: { url: u }\nbuilds:\n  - name: api\n", `"module" is required`},
		{"bad module name", "name: app\nsource: { url: u }\nbuilds:\n  - name: api\n    module: ../x\n", "invalid module name"},
		{"duplicate", build("  - name: api\n    module: docker\n"), `duplicate build name "api"`},
		{"abs dir", build("    dir: /etc\n"), "must be a relative path inside the repository"},
		{"dotdot dir", build("    dir: ../x\n"), "must be a relative path inside the repository"},
		{"unknown root key", minimal + "namee: x\n", "field namee not found"},
		{"unknown build key", build("    wtach: [a]\n"), "field wtach not found"},
		{"unknown notify key", minimal + "notify: { chanels: [] }\n", "field chanels not found"},
		{"bad notify on", minimal + "notify: { on: [always] }\n", `notify.on: "always" is not one of start, success, failure`},
		{"bad strategy", minimal + "defaults: { version: { strategy: semver } }\n", `"semver" is not supported`},
		{"fail attempts", build("    fail_attempts: 0\n"), "fail_attempts must be at least 1"},
		{"timeout", build("    timeout: 0s\n"), "timeout must be positive"},
		{"test timeout", minimal + "defaults: { test_timeout: 0s }\n", "test_timeout must be positive"},
		{"log level", minimal + "log: { level: loud }\n", "log.level"},
		{"unset var in params", build("    params: { image: \"${OB_NOT_SET_1}/x\" }\n"), "environment variable OB_NOT_SET_1 is not set"},
		{"unset var in env", build("    env: { A: \"${OB_NOT_SET_2}\" }\n"), "environment variable OB_NOT_SET_2 is not set"},
		{"bad watch pattern", build("    watch: [\"a[\"]\n"), "watch: invalid pattern"},
		{"bad ignore pattern", build("    ignore: [\"/abs\"]\n"), "ignore: invalid pattern"},
		{"unset var in url", "name: app\nsource: { url: \"${OB_NOT_SET_3}\" }\n", "environment variable OB_NOT_SET_3 is not set"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := Load(write(t, c.body))
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err = %v, want it to contain %q", err, c.want)
			}
		})
	}
}

func TestDiscover(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"b.yaml", "a.yaml", "notes.txt", "c.yml"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	files, err := Discover(dir)
	want := []string{filepath.Join(dir, "a.yaml"), filepath.Join(dir, "b.yaml")}
	if err != nil || !reflect.DeepEqual(files, want) {
		t.Fatalf("files %v err %v", files, err)
	}
	files, err = Discover(filepath.Join(dir, "b.yaml"))
	if err != nil || len(files) != 1 || files[0] != filepath.Join(dir, "b.yaml") {
		t.Fatalf("files %v err %v", files, err)
	}
	if _, err := Discover(filepath.Join(dir, "missing")); err == nil {
		t.Fatal("an explicit missing path must be an error")
	}
	asUser(t, 1000, t.TempDir())
	files, err = Discover("")
	if err != nil || len(files) != 0 {
		t.Fatalf("a missing default dir is an empty list: %v %v", files, err)
	}
}

func TestReport(t *testing.T) {
	t.Run("defaults", func(t *testing.T) {
		cfg, err := Load(write(t, minimal))
		if err != nil {
			t.Fatal(err)
		}
		if cfg.Report.URL != "" || cfg.Report.Timeout != Duration(10*time.Second) {
			t.Errorf("report = %+v", cfg.Report)
		}
	})
	t.Run("expands and resolves paths", func(t *testing.T) {
		t.Setenv("OB_REPORT_URL", "https://deploy.example.internal:8443/api/v1/products/myapp/builds/report")
		file := write(t, minimal+"report: { url: \"${OB_REPORT_URL}\", token_file: token, ca_file: /etc/ca.pem, timeout: 3s }\n")
		cfg, err := Load(file)
		if err != nil {
			t.Fatal(err)
		}
		r := cfg.Report
		if r.URL != "https://deploy.example.internal:8443/api/v1/products/myapp/builds/report" ||
			r.TokenFile != filepath.Join(filepath.Dir(file), "token") || r.CAFile != "/etc/ca.pem" || r.Timeout != Duration(3*time.Second) {
			t.Errorf("report = %+v", r)
		}
	})
	t.Run("token over loopback or https, or no token", func(t *testing.T) {
		for _, url := range []string{"http://127.0.0.1:8080/x", "http://localhost/x", "http://[::1]/x", "https://deploy.example/x"} {
			if _, err := Load(write(t, minimal+"report: { url: \""+url+"\", token_file: t }\n")); err != nil {
				t.Errorf("%s: %v", url, err)
			}
		}
		if _, err := Load(write(t, minimal+"report: { url: \"http://deploy.example/x\" }\n")); err != nil {
			t.Error(err)
		}
	})
	cases := []struct{ name, report, want string }{
		{"not http", `{ url: "ftp://h.example/secretpath?k=secretq" }`, "report.url must be an http:// or https:// URL with a host"},
		{"no host", `{ url: "https:///secretpath?k=secretq" }`, "report.url must be an http:// or https:// URL with a host"},
		{"garbage", `{ url: "http://[bad/secretpath?k=secretq" }`, "report.url must be an http:// or https:// URL with a host"},
		{"token without url", `{ token_file: t }`, "report.token_file and report.ca_file need report.url"},
		{"ca without url", `{ ca_file: c }`, "report.token_file and report.ca_file need report.url"},
		{"clear text", `{ url: "http://deploy.example/secretpath?k=secretq", token_file: t }`, "report.token_file: the token would be sent in clear text; use https in report.url, or a loopback address"},
		{"timeout", `{ url: "https://h.example/secretpath?k=secretq", timeout: 0s }`, "report.timeout must be positive"},
		{"unset var", `{ url: "${OB_NOT_SET_4}/secretpath" }`, "report.url: environment variable OB_NOT_SET_4 is not set"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := Load(write(t, minimal+"report: "+c.report+"\n"))
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err = %v, want it to contain %q", err, c.want)
			}
			if strings.Contains(err.Error(), "secretpath") || strings.Contains(err.Error(), "secretq") {
				t.Errorf("the error prints the URL: %v", err)
			}
		})
	}
}
