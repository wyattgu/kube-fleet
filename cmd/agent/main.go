package main

import (
	"context"
	"github.com/spf13/cobra"
	"kube-fleet/internal/agent"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
)

func main() {
	if err := rootCommand().Execute(); err != nil {
		os.Exit(1)
	}
}
func rootCommand() *cobra.Command {
	root := &cobra.Command{Use: "agent", SilenceUsage: true}
	var dir string
	root.PersistentFlags().StringVar(&dir, "dir", "/etc/kube-fleet/agent", "agent state directory")
	var server, ca, tokenFile, name, ip string
	enroll := &cobra.Command{Use: "enroll", Args: cobra.NoArgs, RunE: func(*cobra.Command, []string) error {
		b, err := os.ReadFile(tokenFile)
		if err != nil {
			return err
		}
		if err = os.MkdirAll(filepath.Dir(dir), 0700); err != nil {
			return err
		}
		if err = agent.Enroll(dir, server, ca, strings.TrimSpace(string(b))); err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(dir, "server"), []byte(server), 0600)
	}}
	register := &cobra.Command{Use: "register", Args: cobra.NoArgs, RunE: func(*cobra.Command, []string) error {
		b, err := os.ReadFile(tokenFile)
		if err != nil {
			return err
		}
		ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer cancel()
		if name == "" {
			hostname, e := os.Hostname()
			if e != nil {
				return e
			}
			name = strings.ToLower(strings.Split(hostname, ".")[0])
		}
		if ip == "" || ip == "auto" {
			ip, err = agent.DetectAddress(server)
			if err != nil {
				return err
			}
		}
		return agent.Register(ctx, dir, server, ca, strings.TrimSpace(string(b)), name, ip)
	}}
	for _, cmd := range []*cobra.Command{enroll, register} {
		cmd.Flags().StringVar(&server, "server", "", "controller HTTPS URL")
		cmd.Flags().StringVar(&ca, "ca", "", "trusted controller CA file")
		cmd.Flags().StringVar(&tokenFile, "token-file", "", "bootstrap token file")
		for _, f := range []string{"server", "ca", "token-file"} {
			_ = cmd.MarkFlagRequired(f)
		}
	}
	register.Flags().StringVar(&name, "name", "", "node name")
	register.Flags().StringVar(&ip, "ip", "", "node private IP")

	run := &cobra.Command{Use: "run", Args: cobra.NoArgs, RunE: func(*cobra.Command, []string) error {
		b, err := os.ReadFile(filepath.Join(dir, "server"))
		if err != nil {
			return err
		}
		ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer cancel()
		err = agent.Run(ctx, dir, strings.TrimSpace(string(b)))
		if err == context.Canceled {
			return nil
		}
		return err
	}}
	root.AddCommand(enroll, register, run)
	return root
}
