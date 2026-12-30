package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/spf13/cobra"
	"kube-fleet/internal/fleet"
)

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	root := &cobra.Command{Use: "controller", Short: "Debian Kubernetes installation and node management", SilenceUsage: true, CompletionOptions: cobra.CompletionOptions{DisableDefaultCmd: true}}
	var network string
	generate := &cobra.Command{Use: "generate", Short: "生成可编辑的集群配置", Args: cobra.NoArgs, RunE: func(*cobra.Command, []string) error { return fleet.Generate(network) }}
	generate.Flags().StringVar(&network, "network", "calico", "CNI 插件：calico 或 cilium")
	root.AddCommand(
		&cobra.Command{Use: "flight", Short: "检查系统、网络和现有配置", Args: cobra.NoArgs, RunE: func(*cobra.Command, []string) error { return fleet.Flight(os.Stdout) }},
		generate,
		&cobra.Command{Use: "init", Short: "初始化首个控制平面并生成节点引导文件", Args: cobra.NoArgs, RunE: func(*cobra.Command, []string) error { return fleet.Init(ctx) }},
		&cobra.Command{Use: "node", Short: "初始化本节点并运行 Agent", Args: cobra.NoArgs, RunE: func(*cobra.Command, []string) error { return fleet.Node(ctx) }},
		&cobra.Command{Use: "watch", Short: "持续查看任务与节点状态", Args: cobra.NoArgs, RunE: func(*cobra.Command, []string) error { return fleet.Watch(ctx, os.Stdout) }},
		statusCommand(),
		uninstallCommand(),
		cancelUninstallCommand(),
		&cobra.Command{Use: "serve", Hidden: true, Args: cobra.NoArgs, RunE: func(*cobra.Command, []string) error { return fleet.Serve() }},
	)
	if err := root.ExecuteContext(ctx); err != nil {
		os.Exit(1)
	}
}
