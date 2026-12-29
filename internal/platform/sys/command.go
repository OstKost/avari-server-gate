package sys

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"strings"
)

// Runner is the injected command abstraction shared by node controllers,
// credential adapters and cascade actuators.
type Runner interface {
	Run(ctx context.Context, stdin, name string, args ...string) (string, error)
}

// ExecRunner executes commands with os/exec and trims captured output.
type ExecRunner struct{}

// Run executes name with args, optionally feeding stdin, and returns trimmed
// stdout. Stderr is included in the error when the command fails.
func (ExecRunner) Run(ctx context.Context, stdin, name string, args ...string) (string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	cmd := exec.CommandContext(ctx, name, args...)
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	out := strings.TrimSpace(stdout.String())
	if err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return out, fmt.Errorf("%w: %s", err, msg)
		}
		return out, err
	}
	return out, nil
}

// RunnerFunc adapts a function to Runner.
type RunnerFunc func(ctx context.Context, stdin, name string, args ...string) (string, error)

func (f RunnerFunc) Run(ctx context.Context, stdin, name string, args ...string) (string, error) {
	return f(ctx, stdin, name, args...)
}

// DefaultRunner returns runner or ExecRunner when it is nil.
func DefaultRunner(runner Runner) Runner {
	if runner != nil {
		return runner
	}
	return ExecRunner{}
}

// RunCommand executes one command with ExecRunner.
func RunCommand(ctx context.Context, stdin, name string, args ...string) (string, error) {
	return ExecRunner{}.Run(ctx, stdin, name, args...)
}
