package fleet

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
	"kube-fleet/internal/agent"
	"kube-fleet/internal/config"
	"kube-fleet/internal/controller"
)

const marker = Home + "/fleet-managed"
const unitDir = "/etc/systemd/system"
const bootstrapDir = Home + "/bootstrap"

const downloadScript = `#!/usr/bin/env bash
set -euo pipefail
umask 077
D=/etc/kube-fleet/bootstrap
export DEBIAN_FRONTEND=noninteractive
command -v curl >/dev/null && test -f /etc/ssl/certs/ca-certificates.crt || {
  apt-get update
  apt-get install -y curl ca-certificates
}
TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT
printf 'Authorization: Bearer %s\n' "$(cat "$D/bootstrap-token")" > "$TMP/header"
curl --fail --silent --show-error --retry 3 --cacert "$D/ca.crt" --header @"$TMP/header" \
  "$(cat "$D/server")/bootstrap/fleet?arch=$(cat "$D/arch")" -o "$TMP/controller"
printf '%s  %s\n' "$(cat "$D/sha256")" "$TMP/controller" | sha256sum --check -
install -m 0755 "$TMP/controller" /usr/local/bin/controller
rm -f "$D/bootstrap-token"
systemctl daemon-reload
systemctl enable --now --no-block kube-fleet-node.service
`

func Serve() error {
	cfg, err := config.Load(ConfigPath)
	if err != nil {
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
	return s.Serve(cfg.Listen)
}

func Init(ctx context.Context) error {
	if err := requireRoot(); err != nil {
		return err
	}
	if runtime.GOOS != "linux" || (runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64") {
		return fmt.Errorf("Linux amd64 or arm64 required")
	}
	cfg, err := config.Load(ConfigPath)
	if err != nil {
		return err
	}
	if len(cfg.Nodes) == 0 || cfg.Nodes[0].Role != "control-plane" || !hasLocalIP(cfg.Nodes[0].IP) {
		return fmt.Errorf("first node must be the local control plane")
	}
	_, stateErr := os.Stat(filepath.Join(cfg.StateDir, "state.json"))
	_, markerErr := os.Stat(marker)
	if stateErr == nil && markerErr != nil {
		return fmt.Errorf("existing controller state is not managed by this workflow; migration required")
	}
	if stateErr != nil && !os.IsNotExist(stateErr) {
		return stateErr
	}
	if os.IsNotExist(stateErr) {
		if _, err = os.Stat(unitDir + "/kube-fleet-controller.service"); err == nil && os.IsNotExist(markerErr) {
			return fmt.Errorf("existing controller service; migration required")
		}
	}
	if err = PrepareAssets(ctx, cfg); err != nil {
		return err
	}
	if err = renderValues(cfg); err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(cfg.StateDir), 0700); err != nil {
		return err
	}
	if os.IsNotExist(stateErr) {
		if err = controller.Init(cfg.StateDir, cfg); err != nil {
			return err
		}
		if err = atomicFile(marker, []byte("kube-fleet simplified workflow v1\n"), 0600); err != nil {
			return err
		}
	}
	s, err := controller.Open(cfg.StateDir)
	if err != nil {
		return err
	}
	if !s.Matches(cfg.Cluster, cfg.Nodes) {
		return fmt.Errorf("configuration differs from initialized state")
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	binary, err := os.ReadFile(exe)
	if err != nil {
		return err
	}
	if real, e := filepath.EvalSymlinks(exe); e != nil || real != Binary {
		if err = atomicFile(Binary, binary, 0755); err != nil {
			return err
		}
	}
	for _, name := range []string{"kube-fleet-controller.service", "kube-fleet-node.service"} {
		b, e := os.ReadFile(Home + "/generated/" + name)
		if e != nil {
			return e
		}
		if e = atomicFile(unitDir+"/"+name, b, 0644); e != nil {
			return e
		}
	}
	if err = command(ctx, "systemctl", "daemon-reload"); err != nil {
		return err
	}
	if err = command(ctx, "systemctl", "enable", "--now", "kube-fleet-controller.service"); err != nil {
		return err
	}
	for i := 0; i < 60; i++ {
		if _, e := os.Stat(filepath.Join(cfg.StateDir, "admin.sock")); e == nil {
			break
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
	// Publish the exact installed executable for node bootstrap.
	if _, err = controller.Admin(cfg.StateDir, "/publish-fleet", map[string]any{"arch": runtime.GOARCH, "data": binary}); err != nil {
		return err
	}
	raw, err := controller.Admin(cfg.StateDir, "/bootstrap-token", map[string]int{"ttl": 86400})
	if err != nil {
		return err
	}
	var token map[string]string
	if err = json.Unmarshal(raw, &token); err != nil || token["token"] == "" {
		return fmt.Errorf("invalid bootstrap token response")
	}
	s, err = controller.Open(cfg.StateDir)
	if err != nil {
		return err
	}
	tokens := s.EnrollmentTokens()
	ca, err := os.ReadFile(filepath.Join(cfg.StateDir, "ca.crt"))
	if err != nil {
		return err
	}
	hash := sha256.Sum256(binary)
	_, port, err := net.SplitHostPort(cfg.Listen)
	if err != nil {
		return fmt.Errorf("invalid listen address: %w", err)
	}
	server := "https://" + net.JoinHostPort(cfg.TLSHost, port)
	nodeService, err := os.ReadFile(Home + "/generated/kube-fleet-node.service")
	if err != nil {
		return err
	}
	for _, n := range cfg.Nodes {
		nodeToken, ok := tokens[n.Name]
		if !ok {
			continue
		}
		nc := NodeConfig{Server: server, Name: n.Name, IP: n.IP, CAFile: bootstrapDir + "/ca.crt", TokenFile: bootstrapDir + "/node.token"}
		nodeYAML, e := yaml.Marshal(nc)
		if e != nil {
			return e
		}
		files := map[string][]byte{
			NodePath: nodeYAML, bootstrapDir + "/ca.crt": ca, bootstrapDir + "/node.token": []byte(nodeToken),
			bootstrapDir + "/bootstrap-token": []byte(token["token"]), bootstrapDir + "/server": []byte(server),
			bootstrapDir + "/arch": []byte(runtime.GOARCH), bootstrapDir + "/sha256": []byte(hex.EncodeToString(hash[:])),
			"/usr/local/sbin/kube-fleet-download": []byte(downloadScript),
			unitDir + "/kube-fleet-node.service":  nodeService,
		}
		dir := filepath.Join(BundleDir, n.Name)
		for path, data := range map[string][]byte{"node.yaml": nodeYAML, "ca.crt": ca, "node.token": []byte(nodeToken)} {
			if e = atomicFile(filepath.Join(dir, path), data, 0600); e != nil {
				return e
			}
		}
		type cloudFile struct {
			Path        string `json:"path"`
			Permissions string `json:"permissions"`
			Encoding    string `json:"encoding"`
			Content     string `json:"content"`
		}
		cloud := struct {
			Files []cloudFile `json:"write_files"`
			Run   [][]string  `json:"runcmd"`
		}{}
		for path, data := range files {
			mode := "0600"
			if path == "/usr/local/sbin/kube-fleet-download" {
				mode = "0700"
			}
			if strings.HasPrefix(path, unitDir+"/") {
				mode = "0644"
			}
			cloud.Files = append(cloud.Files, cloudFile{path, mode, "b64", base64.StdEncoding.EncodeToString(data)})
		}
		if e = atomicFile(filepath.Join(dir, "bootstrap.sh"), renderBootstrap(files), 0600); e != nil {
			return e
		}
		cloud.Run = [][]string{{"/bin/bash", "/usr/local/sbin/kube-fleet-download"}}
		b, e := json.MarshalIndent(cloud, "", "  ")
		if e != nil {
			return e
		}
		if e = atomicFile(filepath.Join(dir, "cloud-init.yaml"), append([]byte("#cloud-config\n"), b...), 0600); e != nil {
			return e
		}
	}
	// The first control plane runs on this host.
	first := cfg.Nodes[0]
	if _, ok := tokens[first.Name]; ok {
		dir := filepath.Join(BundleDir, first.Name)
		for src, dst := range map[string]string{"node.yaml": NodePath, "ca.crt": bootstrapDir + "/ca.crt", "node.token": bootstrapDir + "/node.token"} {
			b, e := os.ReadFile(filepath.Join(dir, src))
			if e != nil {
				return e
			}
			if e = atomicFile(dst, b, 0600); e != nil {
				return e
			}
		}
	}
	if err = command(ctx, "systemctl", "enable", "--now", "--no-block", "kube-fleet-node.service"); err != nil {
		return err
	}
	if _, err = controller.Admin(cfg.StateDir, "/apply", cfg); err != nil {
		return err
	}
	fmt.Printf("Installation queued. Node bundles: %s\n", BundleDir)
	for _, n := range cfg.Nodes {
		if n.Name != first.Name {
			if _, ok := tokens[n.Name]; ok {
				fmt.Printf("Provision %s with %s/%s/cloud-init.yaml or bootstrap.sh (secret, expires in 24h)\n", n.Name, BundleDir, n.Name)
			}
		}
	}
	fmt.Println("Run controller watch to observe progress.")
	return nil
}

func Node(ctx context.Context) error {
	if err := requireRoot(); err != nil {
		return err
	}
	b, err := os.ReadFile(NodePath)
	if err != nil {
		return fmt.Errorf("read %s: %w", NodePath, err)
	}
	var cfg NodeConfig
	if err = yaml.Unmarshal(b, &cfg); err != nil {
		return err
	}
	if cfg.Name == "" || !hasLocalIP(cfg.IP) || cfg.Server == "" || cfg.CAFile == "" || cfg.TokenFile == "" {
		return fmt.Errorf("invalid node configuration or IP is not local")
	}
	unlock, err := nodeLock()
	if err != nil {
		return err
	}
	defer unlock()
	dir := Home + "/agent"
	if _, err = os.Stat(filepath.Join(dir, "client.crt")); os.IsNotExist(err) {
		token, e := os.ReadFile(cfg.TokenFile)
		if e != nil {
			return e
		}
		if e = agent.Enroll(dir, cfg.Server, cfg.CAFile, strings.TrimSpace(string(token))); e != nil {
			return e
		}
		if e = atomicFile(filepath.Join(dir, "server"), []byte(cfg.Server), 0600); e != nil {
			return e
		}
		_ = os.Remove(cfg.TokenFile)
	} else if err != nil {
		return err
	} else {
		server, e := os.ReadFile(filepath.Join(dir, "server"))
		if e != nil || strings.TrimSpace(string(server)) != cfg.Server {
			return fmt.Errorf("existing agent belongs to a different controller or is incomplete")
		}
	}
	err = agent.Run(ctx, dir, cfg.Server)
	if err == context.Canceled {
		return nil
	}
	return err
}

// renderBootstrap supports existing hosts through a trusted remote-command channel.
// All paths are generated internally and all contents are base64 encoded.
func renderBootstrap(files map[string][]byte) []byte {
	var b strings.Builder
	b.WriteString("#!/usr/bin/env bash\nset -euo pipefail\numask 077\n")
	b.WriteString("install -d -m 0700 /etc/kube-fleet/bootstrap\n")
	b.WriteString("install -d -m 0755 /usr/local/sbin /etc/systemd/system\n")
	paths := make([]string, 0, len(files))
	for path := range files {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	for _, path := range paths {
		mode := "0600"
		if path == "/usr/local/sbin/kube-fleet-download" {
			mode = "0700"
		}
		if strings.HasPrefix(path, unitDir+"/") {
			mode = "0644"
		}
		fmt.Fprintf(&b, "printf '%%s' '%s' | base64 -d > '%s'\nchmod %s '%s'\n", base64.StdEncoding.EncodeToString(files[path]), path, mode, path)
	}
	b.WriteString("/bin/bash /usr/local/sbin/kube-fleet-download\n")
	return []byte(b.String())
}
