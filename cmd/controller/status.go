package main

import (
	"os"

	"github.com/spf13/cobra"
	"kube-fleet/internal/fleet"
)

func statusCommand() *cobra.Command {
	var opts fleet.StatusOptions
	cmd := &cobra.Command{
		Use:   "status",
		Short: "检测安装后集群状态并输出健康报告",
		Args:  cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			return fleet.Status(c.Context(), os.Stdout, opts)
		},
	}
	cmd.Flags().StringVar(&opts.ConfigPath, "config", fleet.ConfigPath, "cluster configuration path")
	cmd.Flags().StringVar(&opts.Kubeconfig, "kubeconfig", "/etc/kubernetes/admin.conf", "kubeconfig path")
	cmd.Flags().StringVar(&opts.StateDir, "state-dir", "", "controller state directory (default from cluster.yaml)")
	cmd.Flags().BoolVar(&opts.JSON, "json", false, "output structured JSON report")
	return cmd
}
