package main

import (
	"context"
	"flag"
	"fmt"
	"kube-fleet/internal/agent"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
)

func fail(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
func flags(name string) *flag.FlagSet { return flag.NewFlagSet(name, flag.ExitOnError) }
func parse(f *flag.FlagSet, args []string) {
	_ = f.Parse(args)
	if f.NArg() != 0 {
		fail(fmt.Errorf("unexpected arguments: %v", f.Args()))
	}
}
func main() {
	if len(os.Args) < 2 {
		fail(fmt.Errorf("usage: agent enroll|run"))
	}
	switch os.Args[1] {
	case "enroll":
		f := flags("agent enroll")
		dir := f.String("dir", "/etc/kube-fleet/agent", "agent directory")
		server := f.String("server", "", "controller HTTPS URL")
		ca := f.String("ca", "", "trusted CA file")
		token := f.String("token-file", "", "one-time token file")
		parse(f, os.Args[2:])
		if *server == "" || *ca == "" || *token == "" {
			fail(fmt.Errorf("--server, --ca and --token-file required"))
		}
		b, err := os.ReadFile(*token)
		fail(err)
		fail(os.MkdirAll(filepath.Dir(*dir), 0700))
		fail(agent.Enroll(*dir, *server, *ca, strings.TrimSpace(string(b))))
		fail(os.WriteFile(filepath.Join(*dir, "server"), []byte(*server), 0600))
	case "run":
		f := flags("agent run")
		dir := f.String("dir", "/etc/kube-fleet/agent", "agent directory")
		parse(f, os.Args[2:])
		b, err := os.ReadFile(filepath.Join(*dir, "server"))
		fail(err)
		ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer cancel()
		fail(agent.Run(ctx, *dir, strings.TrimSpace(string(b))))
	default:
		fail(fmt.Errorf("usage: agent enroll|run"))
	}
}
