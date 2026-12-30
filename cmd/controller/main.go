package main

import (
	"encoding/json"
	"fmt"
	"kube-fleet/internal/config"
	"kube-fleet/internal/controller"
	"kube-fleet/internal/protocol"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"
)

func main() {
	if err := rootCommand().Execute(); err != nil {
		os.Exit(1)
	}
}

func rootCommand() *cobra.Command {
	var path string
	root := &cobra.Command{Use: "controller", SilenceUsage: true}

	root.PersistentFlags().StringVarP(&path, "file", "f", "cluster.yaml", "cluster configuration")
	// Existing automation uses -f; --file and -f share the same flag.
	load := func() (config.File, error) { return config.Load(path) }
	admin := func(route string, body any) error {
		cfg, err := load()
		if err != nil {
			return err
		}
		b, err := controller.Admin(cfg.StateDir, route, body)
		if err != nil {
			return err
		}
		fmt.Println(strings.TrimSpace(string(b)))
		return nil
	}

	root.AddCommand(
		&cobra.Command{
			Use:  "init",
			Args: cobra.NoArgs,
			RunE: func(cmd *cobra.Command, args []string) error {
				cfg, err := load()
				if err != nil {
					return err
				}
				if os.Geteuid() != 0 {
					return fmt.Errorf("root required")
				}
				if _, err = os.Stat(filepath.Join(cfg.StateDir, "state.json")); os.IsNotExist(err) {
					if err = os.MkdirAll(filepath.Dir(cfg.StateDir), 0700); err != nil {
						return err
					}
					if err = controller.Init(cfg.StateDir, cfg); err != nil {
						return err
					}
				} else if err != nil {
					return err
				}
				s, err := controller.Open(cfg.StateDir)
				if err != nil {
					return err
				}
				if !s.Matches(cfg.Cluster, cfg.Nodes) {
					return fmt.Errorf("configuration differs from initialized state")
				}
				if err = s.ExportEnrollmentFiles(); err != nil {
					return err
				}
				fmt.Fprintf(os.Stderr, "Controller listening on %s\n", cfg.Listen)
				return s.Serve(cfg.Listen)
			},
		},
	)

	root.AddCommand(
		&cobra.Command{
			Use:  "apply",
			Args: cobra.NoArgs,
			RunE: func(*cobra.Command, []string) error {
				cfg, err := load()
				if err != nil {
					return err
				}
				return admin("/apply", cfg)
			},
		},
	)
	var watch bool
	status := &cobra.Command{
		Use:  "status",
		Args: cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			cfg, err := load()
			if err != nil {
				return err
			}
			last := ""
			for {
				jobs, e := controller.Status(cfg.StateDir)
				if e != nil {
					return e
				}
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
				if e != nil {
					return e
				}
				if string(b) != last {
					fmt.Println(string(b))
					last = string(b)
				}
				if !watch || done {
					return nil
				}
				time.Sleep(2 * time.Second)
			}
		},
	}
	status.Flags().BoolVar(&watch, "watch", false, "follow task status")
	root.AddCommand(status)
	var mode, confirm string
	uninstall := &cobra.Command{
		Use:  "uninstall",
		Args: cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			cfg, err := load()
			if err != nil {
				return err
			}
			expected, err := controller.UninstallConfirmation(cfg.Cluster.Endpoint, mode)
			if err != nil {
				return err
			}
			if confirm == "" {
				fmt.Printf("Mode: %s\nAPI: %s\nReset order: ", mode, cfg.Cluster.Endpoint)
				raw, e := controller.Admin(cfg.StateDir, "/nodes", nil)
				if e != nil {
					return e
				}
				var managed []struct {
					protocol.Node
					Removed bool `json:"removed"`
				}
				if e = json.Unmarshal(raw, &managed); e != nil {
					return e
				}
				var active []protocol.Node
				for _, n := range managed {
					if !n.Removed {
						active = append(active, n.Node)
					}
				}
				for _, n := range controller.RemovalOrder(active) {
					fmt.Printf("%s ", n.Name)
				}
				fmt.Printf(
					"\nCluster data will be deleted. To execute, pass --confirm '%s'\n",
					expected,
				)
				return nil
			}
			if confirm != expected {
				return fmt.Errorf("confirmation mismatch")
			}
			return admin(
				"/uninstall",
				controller.UninstallRequest{Config: cfg, Mode: mode, Confirm: confirm},
			)
		},
	}
	uninstall.Flags().StringVar(&mode, "mode", "full", "full, cluster or legacy-cluster")
	uninstall.Flags().StringVar(&confirm, "confirm", "", "explicit confirmation")
	root.AddCommand(uninstall)
	var cancel string
	cancelCmd := &cobra.Command{
		Use:  "cancel-uninstall",
		Args: cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			cfg, err := load()
			if err != nil {
				return err
			}
			if cancel != "CANCEL:"+cfg.Cluster.Endpoint {
				return fmt.Errorf("pass --confirm 'CANCEL:%s'", cfg.Cluster.Endpoint)
			}
			return admin("/cancel-uninstall", map[string]string{"confirm": cancel})
		},
	}
	cancelCmd.Flags().StringVar(&cancel, "confirm", "", "cancellation confirmation")
	root.AddCommand(cancelCmd)
	tokens := &cobra.Command{Use: "bootstrap-token"}
	var ttl time.Duration
	create := &cobra.Command{
		Use:  "create",
		Args: cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			return admin("/bootstrap-token", map[string]int{"ttl": int(ttl.Seconds())})
		},
	}
	create.Flags().DurationVar(&ttl, "ttl", 30*time.Minute, "bootstrap token lifetime")
	var tokenFile string
	revoke := &cobra.Command{
		Use:  "revoke",
		Args: cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			b, err := os.ReadFile(tokenFile)
			if err != nil {
				return err
			}
			return admin(
				"/revoke-bootstrap",
				map[string]string{"token": strings.TrimSpace(string(b))},
			)
		},
	}
	revoke.Flags().StringVar(&tokenFile, "token-file", "", "file containing raw token")
	_ = revoke.MarkFlagRequired("token-file")
	tokens.AddCommand(create, revoke)
	root.AddCommand(tokens)
	nodes := &cobra.Command{Use: "node"}
	nodes.AddCommand(
		&cobra.Command{
			Use:  "list",
			Args: cobra.NoArgs,
			RunE: func(*cobra.Command, []string) error { return admin("/nodes", nil) },
		},
	)
	nodes.AddCommand(
		&cobra.Command{
			Use:  "pending",
			Args: cobra.NoArgs,
			RunE: func(*cobra.Command, []string) error { return admin("/registrations", nil) },
		},
	)
	var id, name, ip, role string
	approve := &cobra.Command{
		Use:  "approve",
		Args: cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			return admin(
				"/approve-node",
				map[string]string{"id": id, "name": name, "ip": ip, "role": role},
			)
		},
	}
	approve.Flags().StringVar(&id, "id", "", "registration ID")
	approve.Flags().StringVar(&name, "name", "", "verified node name")
	approve.Flags().StringVar(&ip, "ip", "", "verified node IP")
	approve.Flags().StringVar(&role, "role", "worker", "worker or existing control-plane")
	for _, f := range []string{"id", "name", "ip"} {
		_ = approve.MarkFlagRequired(f)
	}
	var removeName, removeConfirm string
	remove := &cobra.Command{
		Use:  "remove",
		Args: cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			if removeConfirm != "DELETE:"+removeName {
				return fmt.Errorf("pass --confirm 'DELETE:%s' to drain and delete", removeName)
			}
			return admin(
				"/remove-node",
				map[string]string{"name": removeName, "confirm": removeConfirm},
			)
		},
	}
	remove.Flags().StringVar(&removeName, "name", "", "dynamic worker name")
	remove.Flags().StringVar(&removeConfirm, "confirm", "", "deletion confirmation")
	_ = remove.MarkFlagRequired("name")
	nodes.AddCommand(approve, remove)
	root.AddCommand(nodes)
	var rolloutNode, rolloutArch, rolloutHash, rolloutConfirm string
	agents := &cobra.Command{Use: "agent"}
	rollout := &cobra.Command{
		Use:  "rollout",
		Args: cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			expected := "ROLLOUT:" + rolloutNode + ":" + rolloutHash
			if rolloutConfirm != expected {
				return fmt.Errorf("pass --confirm '%s'", expected)
			}
			return admin(
				"/rollout-agent",
				map[string]string{
					"name":    rolloutNode,
					"arch":    rolloutArch,
					"sha256":  rolloutHash,
					"confirm": rolloutConfirm,
				},
			)
		},
	}
	rollout.Flags().StringVar(&rolloutNode, "node", "", "target node")
	rollout.Flags().StringVar(&rolloutArch, "arch", "amd64", "Linux architecture")
	rollout.Flags().StringVar(&rolloutHash, "sha256", "", "published artifact SHA256")
	rollout.Flags().StringVar(&rolloutConfirm, "confirm", "", "rollout confirmation")
	_ = rollout.MarkFlagRequired("node")
	_ = rollout.MarkFlagRequired("sha256")
	agents.AddCommand(rollout)
	root.AddCommand(agents)
	artifacts := &cobra.Command{Use: "artifact"}
	var arch, file string
	publish := &cobra.Command{
		Use:  "publish",
		Args: cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			st, err := os.Stat(file)
			if err != nil {
				return err
			}
			if st.Size() > 64<<20 {
				return fmt.Errorf("artifact exceeds 64 MiB")
			}
			b, err := os.ReadFile(file)
			if err != nil {
				return err
			}
			return admin("/publish-agent", map[string]any{"arch": arch, "data": b})
		},
	}
	publish.Flags().StringVar(&arch, "arch", "amd64", "Linux architecture")
	publish.Flags().StringVar(&file, "binary", "", "agent binary on controller host")

	_ = publish.MarkFlagRequired("binary")
	var infoArch string
	info := &cobra.Command{
		Use:  "info",
		Args: cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			return admin("/artifact-info", map[string]string{"arch": infoArch})
		},
	}
	info.Flags().StringVar(&infoArch, "arch", "amd64", "Linux architecture")
	artifacts.AddCommand(info)
	artifacts.AddCommand(publish)
	root.AddCommand(artifacts)
	return root
}
