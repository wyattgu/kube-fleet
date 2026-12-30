package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"kube-fleet/internal/config"
	"kube-fleet/internal/controller"
	"os"
	"path/filepath"
	"time"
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
		fail(fmt.Errorf("usage: controller init|apply|status|uninstall|cancel-uninstall -f config.yaml"))
	}
	cmd := os.Args[1]
	f := flags("controller " + cmd)
	path := f.String("f", "cluster.yaml", "configuration file")
	watch := f.Bool("watch", false, "follow task status")
	mode := f.String("mode", "full", "uninstall mode: full, cluster, legacy-cluster")
	confirm := f.String("confirm", "", "explicit uninstall confirmation")
	parse(f, os.Args[2:])
	cfg, err := config.Load(*path)
	fail(err)
	switch cmd {
	case "init":
		if os.Geteuid() != 0 {
			fail(fmt.Errorf("root required"))
		}
		if _, err = os.Stat(filepath.Join(cfg.StateDir, "state.json")); os.IsNotExist(err) {
			fail(os.MkdirAll(filepath.Dir(cfg.StateDir), 0700))
			fail(controller.Init(cfg.StateDir, cfg))
		} else if err != nil {
			fail(err)
		}
		s, e := controller.Open(cfg.StateDir)
		fail(e)
		if !s.Matches(cfg.Cluster, cfg.Nodes) {
			fail(fmt.Errorf("configuration differs from initialized state"))
		}
		fail(s.ExportEnrollmentFiles())
		fmt.Fprintf(os.Stderr, "Controller listening on %s; enrollment files in %s\n", cfg.Listen, filepath.Join(cfg.StateDir, "enrollment"))
		fail(s.Serve(cfg.Listen))
	case "apply":
		b, e := controller.Admin(cfg.StateDir, "/apply", cfg)
		fail(e)
		fmt.Print(string(b))
	case "cancel-uninstall":
		if *confirm != "CANCEL:"+cfg.Cluster.Endpoint {
			fail(fmt.Errorf("pass --confirm 'CANCEL:%s'", cfg.Cluster.Endpoint))
		}
		b, e := controller.Admin(cfg.StateDir, "/cancel-uninstall", map[string]string{"confirm": *confirm})
		fail(e)
		fmt.Print(string(b))
	case "uninstall":
		confirmation, e := controller.UninstallConfirmation(cfg.Cluster.Endpoint, *mode)
		fail(e)
		if *confirm == "" {
			fmt.Printf("Mode: %s\nAPI: %s\nReset order: ", *mode, cfg.Cluster.Endpoint)
			for _, n := range controller.RemovalOrder(cfg.Nodes) {
				fmt.Printf("%s ", n.Name)
			}
			fmt.Printf("\nAll nodes are checked before reset. Cluster data will be deleted.\nTo execute, pass --confirm '%s'\n", confirmation)
			return
		}
		if *confirm != confirmation {
			fail(fmt.Errorf("confirmation mismatch"))
		}
		b, e := controller.Admin(cfg.StateDir, "/uninstall", controller.UninstallRequest{Config: cfg, Mode: *mode, Confirm: *confirm})
		fail(e)
		fmt.Print(string(b))
	case "status":
		last := ""
		for {
			jobs, e := controller.Status(cfg.StateDir)
			fail(e)
			type row struct {
				Name   string `json:"node"`
				Kind   string `json:"task"`
				Status string `json:"status"`
				Error  string `json:"error,omitempty"`
			}
			rows := []row{}
			done := true
			for _, j := range jobs {
				rows = append(rows, row{j.Task.Name, j.Task.Kind, j.Status, j.Error})
				if j.Status == "pending" || j.Status == "running" {
					done = false
				}
			}
			b, e := json.MarshalIndent(rows, "", "  ")
			fail(e)
			if string(b) != last {
				fmt.Println(string(b))
				last = string(b)
			}
			if !*watch || done {
				return
			}
			time.Sleep(2 * time.Second)
		}
	default:
		fail(fmt.Errorf("usage: controller init|apply|status|uninstall|cancel-uninstall -f config.yaml"))
	}
}
