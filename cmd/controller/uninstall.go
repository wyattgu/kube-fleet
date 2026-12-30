package main

import (
	"encoding/json"
	"fmt"
	"kube-fleet/internal/config"
	"kube-fleet/internal/controller"
	"kube-fleet/internal/fleet"
	"kube-fleet/internal/protocol"

	"github.com/spf13/cobra"
)

func uninstallCommand() *cobra.Command {
	var mode, confirm string
	cmd := &cobra.Command{
		Use:   "uninstall",
		Short: "卸载集群并还原受管系统状态",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			cfg, err := config.Load(fleet.ConfigPath)
			if err != nil {
				return err
			}
			expected, err := controller.UninstallConfirmation(cfg.Cluster.Endpoint, mode)
			if err != nil {
				return err
			}
			if confirm == "" {
				raw, err := controller.Admin(cfg.StateDir, "/nodes", nil)
				if err != nil {
					return err
				}
				var managed []struct {
					protocol.Node
					Removed bool `json:"removed"`
				}
				if err = json.Unmarshal(raw, &managed); err != nil {
					return err
				}
				var active []protocol.Node
				for _, n := range managed {
					if !n.Removed {
						active = append(active, n.Node)
					}
				}
				fmt.Printf("Mode: %s\nAPI: %s\nReset order: ", mode, cfg.Cluster.Endpoint)
				for _, n := range controller.RemovalOrder(active) {
					fmt.Printf("%s ", n.Name)
				}
				fmt.Printf("\nCluster data will be deleted. To execute, pass --confirm '%s'\n", expected)
				return nil
			}
			if confirm != expected {
				return fmt.Errorf("confirmation mismatch")
			}
			_, err = controller.Admin(cfg.StateDir, "/uninstall", controller.UninstallRequest{
				Config: cfg, Mode: mode, Confirm: confirm,
			})
			return err
		},
	}
	cmd.Flags().StringVar(&mode, "mode", "full", "full, cluster or legacy-cluster")
	cmd.Flags().StringVar(&confirm, "confirm", "", "explicit confirmation")
	return cmd
}

func cancelUninstallCommand() *cobra.Command {
	var confirm string
	cmd := &cobra.Command{
		Use:   "cancel-uninstall",
		Short: "在 reset 派发前取消卸载队列",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			cfg, err := config.Load(fleet.ConfigPath)
			if err != nil {
				return err
			}
			expected := "CANCEL:" + cfg.Cluster.Endpoint
			if confirm != expected {
				return fmt.Errorf("pass --confirm '%s'", expected)
			}
			_, err = controller.Admin(cfg.StateDir, "/cancel-uninstall", map[string]string{"confirm": confirm})
			return err
		},
	}
	cmd.Flags().StringVar(&confirm, "confirm", "", "cancellation confirmation")
	return cmd
}
