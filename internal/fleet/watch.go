package fleet

import (
	"context"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"time"

	"kube-fleet/internal/config"
	"kube-fleet/internal/controller"
)

func Watch(ctx context.Context, w io.Writer) error {
	cfg, err := config.Load(ConfigPath)
	if err != nil {
		return err
	}
	last := ""
	for {
		jobs, err := controller.Status(cfg.StateDir)
		if err != nil {
			return err
		}
		var out strings.Builder
		for _, j := range jobs {
			fmt.Fprintf(&out, "%-16s %-20s %s", j.Task.Name, j.Task.Kind, j.Status)
			if j.Error != "" {
				fmt.Fprintf(&out, " (%s)", j.Error)
			}
			out.WriteByte('\n')
		}
		if p, e := exec.LookPath("kubectl"); e == nil {
			if b, e := exec.CommandContext(ctx, p, "--kubeconfig", "/etc/kubernetes/admin.conf", "get", "nodes", "-o", "wide").Output(); e == nil {
				fmt.Fprintf(&out, "\n%s", b)
			}
		}
		if out.String() != last {
			fmt.Fprintln(w, "---", time.Now().Format(time.RFC3339), "---")
			fmt.Fprint(w, out.String())
			last = out.String()
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(5 * time.Second):
		}
	}
}
