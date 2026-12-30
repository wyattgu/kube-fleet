package system

import (
	"context"
	"fmt"
	"regexp"
)

var pkgPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9+.-]*(?::[a-z0-9-]+)?(?:=[0-9A-Za-z.+:~_-]+)?$`)

func ValidatePackages(packages []string) error {
	if len(packages) == 0 || len(packages) > 100 {
		return fmt.Errorf("1 to 100 packages required")
	}
	for _, p := range packages {
		if !pkgPattern.MatchString(p) {
			return fmt.Errorf("invalid package %q", p)
		}
	}
	return nil
}
func Apt(ctx context.Context, packages []string) error {
	if err := root(); err != nil {
		return err
	}
	if len(packages) == 0 || len(packages) > 100 {
		return fmt.Errorf("1 to 100 packages required")
	}
	for _, p := range packages {
		if !pkgPattern.MatchString(p) {
			return fmt.Errorf("invalid package %q", p)
		}
	}
	if err := run(ctx, "apt-get", "update"); err != nil {
		return err
	}
	args := append([]string{"install", "-y", "--no-install-recommends", "--"}, packages...)
	return run(ctx, "apt-get", args...)
}
