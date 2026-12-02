package notify

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os/exec"
	"strings"
	"syscall"
	"time"

	"github.com/alekzonder/onebuilder/internal/config"
)

// DefaultTimeout bounds one call of onenotify.
const DefaultTimeout = 30 * time.Second

// Sender hands messages to onenotify.
type Sender struct {
	Notify config.Notify
	Log    *slog.Logger
	// Timeout bounds one call; zero means DefaultTimeout.
	Timeout time.Duration
}

func (s *Sender) args(m Message) []string {
	var args []string
	if s.Notify.Config != "" {
		args = append(args, "-c", s.Notify.Config)
	}
	args = append(args, "send", "--title", m.Title, "--level", m.Level, "--text-file", "-")
	for _, tag := range s.Notify.Tags {
		args = append(args, "--tag", tag)
	}
	for _, ch := range s.Notify.Channels {
		args = append(args, "--channel", ch)
	}
	return args
}

// Send runs "onenotify send" with the message. A notification that cannot
// be handed over is a warning in the log and nothing more: it never changes
// the result of a build.
func (s *Sender) Send(ctx context.Context, m Message) {
	if !s.Notify.Enabled {
		return
	}
	timeout := s.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, s.Notify.Command, s.args(m)...)
	cmd.Stdin = strings.NewReader(m.Text)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = time.Second
	err := cmd.Run()
	if err == nil {
		return
	}
	var exit *exec.ExitError
	switch {
	case ctx.Err() != nil:
		s.Log.Warn("notification not sent: onenotify did not finish in time", "title", m.Title, "timeout", timeout.String())
	case errors.As(err, &exit) && exit.ExitCode() == 1:
		// Queued: onenotify delivers it with its next run.
		s.Log.Debug("notification queued by onenotify", "title", m.Title)
	case errors.As(err, &exit):
		s.Log.Warn("notification not sent: onenotify failed", "title", m.Title,
			"error", fmt.Sprintf("exit code %d", exit.ExitCode()), "stderr", Tail(stderr.String(), 5, 500))
	default:
		s.Log.Warn("notification not sent: cannot start onenotify", "title", m.Title, "error", err.Error())
	}
}
