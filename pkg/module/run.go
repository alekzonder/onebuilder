package module

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
	"time"
)

// Module is a complete build module: its description and its two actions.
type Module struct {
	Description Description
	// Current reports the last published artifact; nil without an error
	// means there is none yet. An error means it could not find out.
	Current func(ctx context.Context, req CurrentRequest) (*Artifact, error)
	// Build builds and publishes exactly req.Version and returns the
	// artifact. Everything a person would want to read about the build is
	// written to log. Return Conflict when the version is already taken.
	Build func(ctx context.Context, req BuildRequest, log io.Writer) (*Artifact, error)
}

// Main runs the module with the process arguments and standard streams and
// exits. Call it from func main.
func Main(m Module) {
	os.Exit(Run(m, os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

// Run executes one module invocation and returns the process exit code.
func Run(m Module, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	cmd := ""
	if len(args) > 0 {
		cmd = args[0]
	}
	switch cmd {
	case "describe":
		d := m.Description
		d.Protocol = ProtocolVersion
		return writeJSON(stdout, stderr, d)
	case "current":
		return runCurrent(m, stdin, stdout, stderr)
	case "build":
		return runBuild(m, stdin, stdout, stderr)
	default:
		name := m.Description.Name
		fmt.Fprintf(stderr, "onebuilder-%s is a onebuilder module and is normally started by onebuilder.\n\n"+
			"usage:\n  onebuilder-%s describe   print module description as JSON\n"+
			"  onebuilder-%s current    read a request from stdin, print the last published artifact as JSON\n"+
			"  onebuilder-%s build      read a request from stdin, build and publish, print the outcome as JSON\n",
			name, name, name, name)
		return 2
	}
}

// decode reads one request and checks its protocol version.
func decode(stdin io.Reader, stderr io.Writer, v any, protocol *int) bool {
	if err := json.NewDecoder(stdin).Decode(v); err != nil {
		fmt.Fprintf(stderr, "invalid request: %v\n", err)
		return false
	}
	if *protocol != ProtocolVersion {
		fmt.Fprintf(stderr, "unsupported protocol %d (module speaks protocol %d)\n", *protocol, ProtocolVersion)
		return false
	}
	return true
}

// requestContext is cancelled after the request's timeout and when the
// process is told to stop.
func requestContext(timeoutMS int64) (context.Context, context.CancelFunc) {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	if timeoutMS <= 0 {
		return ctx, stop
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(timeoutMS)*time.Millisecond)
	return ctx, func() { cancel(); stop() }
}

func runCurrent(m Module, stdin io.Reader, stdout, stderr io.Writer) int {
	var req CurrentRequest
	if !decode(stdin, stderr, &req, &req.Protocol) {
		return 2
	}
	ctx, cancel := requestContext(req.TimeoutMS)
	defer cancel()
	var resp CurrentResponse
	art, err := m.Current(ctx, req)
	if err != nil {
		resp.Error = toError(err)
	} else {
		resp.Artifact = art
	}
	return writeJSON(stdout, stderr, resp)
}

func runBuild(m Module, stdin io.Reader, stdout, stderr io.Writer) int {
	var req BuildRequest
	if !decode(stdin, stderr, &req, &req.Protocol) {
		return 2
	}
	ctx, cancel := requestContext(req.TimeoutMS)
	defer cancel()
	var resp BuildResponse
	art, err := m.Build(ctx, req, stderr)
	switch {
	case err != nil:
		resp.Error = toError(err)
	case art == nil:
		resp.Error = &Error{Message: "the module built nothing and gave no reason"}
	default:
		resp.Published = true
		resp.Artifact = art
	}
	return writeJSON(stdout, stderr, resp)
}

type conflictError struct {
	message string
	next    string
}

func (e *conflictError) Error() string { return e.message }

// Conflict is returned by Build when the requested version already exists
// and nothing was published. nextVersion may name the first free version,
// or be empty.
func Conflict(message, nextVersion string) error {
	return &conflictError{message: message, next: nextVersion}
}

func toError(err error) *Error {
	out := &Error{Message: err.Error()}
	var c *conflictError
	if errors.As(err, &c) {
		out.Conflict = true
		out.NextVersion = c.next
	}
	return out
}

// DecodeParams decodes a build's params into v. Unknown keys are errors.
func DecodeParams(raw json.RawMessage, v any) error {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("invalid params: %w", err)
	}
	return nil
}

func writeJSON(stdout, stderr io.Writer, v any) int {
	if err := json.NewEncoder(stdout).Encode(v); err != nil {
		fmt.Fprintf(stderr, "cannot write response: %v\n", err)
		return 1
	}
	return 0
}
