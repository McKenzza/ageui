package gridengine

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Installation locates the clients and captures their Grid Engine environment.
type Installation struct {
	Bin string
	Env []string
}

func Discover(ctx context.Context, root, cell string) (*Installation, error) {
	if !filepath.IsAbs(root) {
		return nil, fmt.Errorf("SGE_ROOT must be an absolute path")
	}

	archCommand := exec.CommandContext(ctx, filepath.Join(root, "util", "arch"))
	archCommand.Env = append(archCommand.Environ(), "SGE_ROOT="+root, "SGE_CELL="+cell)
	output, err := archCommand.Output()
	if err != nil {
		return nil, fmt.Errorf("run SGE_ROOT/util/arch: %w", err)
	}

	arch := strings.TrimSpace(string(output))
	if !filepath.IsLocal(arch) || filepath.Base(arch) != arch || arch == "." {
		return nil, fmt.Errorf("SGE_ROOT/util/arch returned an invalid architecture")
	}

	return &Installation{Bin: filepath.Join(root, "bin", arch), Env: archCommand.Env}, nil
}

// Slots limits concurrent commands. A nil channel disables the limit.
type Slots chan struct{}

// Bound the processes shared by background polls and interactive requests.
// The caller's deadline covers both waiting for capacity and execution.
func (slots Slots) Run(ctx context.Context, run func() error) error {
	if slots != nil {
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return run()
}

// LimitedOutput runs a previously authorized client with a bounded stdout buffer.
// The caller selects the program and validates operands before invoking it.
func (i *Installation) LimitedOutput(ctx context.Context, limit int, program string, args ...string) ([]byte, error) {
	return i.output(ctx, limit, nil, program, args...)
}

// QconfList recognizes the exact C-locale diagnostics for empty SGE lists.
// All other failures must preserve the previous snapshot, including role data.
func (i *Installation) QconfList(ctx context.Context, limit int, option string) ([]byte, error) {
	var empty string
	switch option {
	case "-sql":
		empty = "no cqueue list defined"
	case "-shgrpl":
		empty = "no host group list defined"
	case "-so":
		empty = "no operator defined"
	case "-sm":
		empty = "no manager defined"
	default:
		return nil, errors.New("unsupported qconf list")
	}
	diagnostic := &limitedOutput{limit: 4096}
	data, err := i.output(ctx, limit, diagnostic, "qconf", option)
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 && ctx.Err() == nil && len(data) == 0 && strings.TrimSpace(diagnostic.buf.String()) == empty {
		return []byte{}, nil
	}
	return data, err
}

func (i *Installation) output(ctx context.Context, limit int, diagnostic *limitedOutput, program string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, filepath.Join(i.Bin, program), args...)
	if diagnostic != nil {
		cmd.Stderr = diagnostic
	}
	cmd.Env = append(i.Env[:len(i.Env):len(i.Env)], "LC_ALL=C")
	cmd.WaitDelay = time.Second
	out := limitedOutput{limit: limit}
	cmd.Stdout = &out
	err := cmd.Run()
	return out.buf.Bytes(), err
}

type limitedOutput struct {
	buf   bytes.Buffer
	limit int
}

func (b *limitedOutput) Write(p []byte) (int, error) {
	if len(p) > b.limit-b.buf.Len() {
		return 0, errors.New("output limit")
	}
	return b.buf.Write(p)
}
