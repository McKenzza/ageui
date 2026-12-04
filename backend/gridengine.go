package main

import (
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
)

func checkGridEngine(ctx context.Context, root, cell string) error {
	if !filepath.IsAbs(root) {
		return fmt.Errorf("SGE_ROOT must be an absolute path")
	}

	archCommand := exec.CommandContext(ctx, filepath.Join(root, "util", "arch"))
	archCommand.Env = append(archCommand.Environ(), "SGE_ROOT="+root, "SGE_CELL="+cell)
	output, err := archCommand.Output()
	if err != nil {
		return fmt.Errorf("run SGE_ROOT/util/arch: %w", err)
	}

	arch := strings.TrimSpace(string(output))
	if !filepath.IsLocal(arch) || filepath.Base(arch) != arch || arch == "." {
		return fmt.Errorf("SGE_ROOT/util/arch returned an invalid architecture")
	}

	probe := exec.CommandContext(ctx, filepath.Join(root, "bin", arch, "qstat"), "-xml")
	probe.Env = archCommand.Env
	if err := probe.Run(); err != nil {
		return fmt.Errorf("run Grid Engine qstat: %w", err)
	}
	return nil
}
