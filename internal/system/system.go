// Package system provides independent Debian system profiles.
package system

import (
	"context"
	"fmt"
	"kube-fleet/internal/progress"
	"os"
	"os/exec"
)

func run(ctx context.Context, name string, args ...string) (retErr error) {
	finish := progress.Start(name)
	defer func() { finish(retErr) }()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.Env = append(os.Environ(), "DEBIAN_FRONTEND=noninteractive")
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	return nil
}
func root() error {
	if os.Geteuid() != 0 {
		return fmt.Errorf("root required")
	}
	return nil
}
