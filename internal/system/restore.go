package system

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
)

const snapshotPath = "/var/lib/kube-fleet/install-state.json"

var managedFiles = []string{
	"/etc/containerd/config.toml",
	"/etc/sysctl.d/90-kube-fleet.conf",
	"/etc/modules-load.d/kube-fleet.conf",
	"/etc/apt/keyrings/kube-fleet.gpg",
	"/etc/apt/sources.list.d/kube-fleet.list",
}
var clusterDirs = []string{
	"/etc/kubernetes", "/var/lib/kubelet", "/var/lib/etcd",
	"/etc/cni/net.d", "/var/lib/cni", "/var/lib/calico", "/run/calico", "/run/flannel", "/var/lib/cilium", "/run/cilium",
}
var corePackages = []string{"kubelet", "kubeadm", "kubectl", "containerd"}
var sysctls = []string{"net.bridge.bridge-nf-call-iptables", "net.bridge.bridge-nf-call-ip6tables", "net.ipv4.ip_forward"}

type savedFile struct {
	Exists bool   `json:"exists"`
	Mode   uint32 `json:"mode"`
	Data   []byte `json:"data,omitempty"`
}
type snapshot struct {
	Version          int                  `json:"version"`
	Clean            bool                 `json:"clean"`
	DirtyPaths       []string             `json:"dirtyPaths,omitempty"`
	Files            map[string]savedFile `json:"files"`
	Packages         map[string]string    `json:"packages"`
	Sysctls          map[string]string    `json:"sysctls"`
	RuntimeClean     bool                 `json:"runtimeClean"`
	RootConfigExists bool                 `json:"rootConfigExists"`
}

// Capture records the baseline once, before the first managed operation.
func Capture() error {
	if err := root(); err != nil {
		return err
	}
	if _, err := os.Stat(snapshotPath); err == nil {
		_, err = loadSnapshot()
		return err
	} else if !os.IsNotExist(err) {
		return err
	}
	s := snapshot{Version: 1, Clean: true, Files: map[string]savedFile{}, Packages: map[string]string{}, Sysctls: map[string]string{}}
	entries, e := os.ReadDir("/var/lib/containerd")
	s.RuntimeClean = os.IsNotExist(e) || (e == nil && len(entries) == 0)
	for _, p := range clusterDirs {
		entries, err := os.ReadDir(p)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil || len(entries) > 0 {
			s.Clean = false
			s.DirtyPaths = append(s.DirtyPaths, p)
		}
	}
	for _, p := range managedFiles {
		st, err := os.Lstat(p)
		if os.IsNotExist(err) {
			s.Files[p] = savedFile{}
			continue
		}
		if err != nil {
			return err
		}
		if !st.Mode().IsRegular() {
			return fmt.Errorf("cannot snapshot non-regular file %s", p)
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		s.Files[p] = savedFile{true, uint32(st.Mode().Perm()), b}
	}
	b, err := exec.Command("dpkg-query", "-W", "-f=${binary:Package} ${db:Status-Abbrev} ${Version}\\n").Output()
	if err != nil {
		return fmt.Errorf("record packages: %w", err)
	}
	for _, line := range strings.Split(string(b), "\n") {
		f := strings.Fields(line)
		if len(f) == 3 && len(f[1]) == 2 && f[1][1] == 'i' {
			s.Packages[strings.Split(f[0], ":")[0]] = f[2]
		}
	}
	for _, key := range sysctls {
		b, err := exec.Command("sysctl", "-n", key).Output()
		if err == nil {
			s.Sysctls[key] = strings.TrimSpace(string(b))
		}
	}

	_, err = os.Lstat("/root/.kube/config")
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	s.RootConfigExists = err == nil
	if err = os.MkdirAll(filepath.Dir(snapshotPath), 0700); err != nil {
		return err
	}
	return saveSnapshot(s)
}
func saveSnapshot(s snapshot) error {
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(snapshotPath), ".snapshot-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err = f.Chmod(0600); err == nil {
		_, err = f.Write(b)
	}
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), snapshotPath)
}
func loadSnapshot() (snapshot, error) {
	var s snapshot
	b, err := os.ReadFile(snapshotPath)
	if err != nil {
		return s, fmt.Errorf("installation snapshot unavailable: %w", err)
	}
	if err = json.Unmarshal(b, &s); err != nil {
		return s, err
	}
	if s.Version != 1 || s.Files == nil || s.Packages == nil {
		return s, fmt.Errorf("invalid installation snapshot")
	}
	return s, nil
}

// CheckRestore rejects hosts whose original cluster or runtime state cannot be safely restored.
func CheckRestore(full bool) error {
	s, err := loadSnapshot()
	if err != nil {
		return err
	}
	return validateSnapshot(s, full)
}

func validateSnapshot(s snapshot, full bool) error {
	if !s.Clean {
		return fmt.Errorf("pre-existing cluster paths: %v", s.DirtyPaths)
	}
	if full {
		if !s.RuntimeClean {
			return fmt.Errorf("pre-existing containerd data; full restore refused")
		}
		for _, p := range corePackages {
			if _, ok := s.Packages[p]; ok {
				return fmt.Errorf("pre-existing package %s; automatic full restore refused", p)
			}
		}
		for _, f := range s.Files {
			if f.Exists {
				return fmt.Errorf("pre-existing managed files; automatic full restore refused")
			}
		}
	}
	return nil
}

// CheckFullRestore verifies package removal and runtime isolation before reset.
func CheckFullRestore(ctx context.Context) error {
	if err := CheckRestore(true); err != nil {
		return err
	}
	if err := CheckRuntimeExclusive(ctx, false); err != nil {
		return err
	}
	_, err := purgeCandidates(ctx)
	return err
}

func purgeCandidates(ctx context.Context) ([]string, error) {
	var installed []string
	for _, p := range corePackages {
		b, e := exec.CommandContext(ctx, "dpkg-query", "-W", "-f=${Status}", p).Output()
		if e == nil && strings.HasSuffix(strings.TrimSpace(string(b)), " ok installed") {
			installed = append(installed, p)
		}
	}
	if len(installed) > 0 {
		args := append([]string{"-s", "purge", "--no-auto-remove", "--"}, installed...)
		b, e := exec.CommandContext(ctx, "apt-get", args...).CombinedOutput()
		if e != nil {
			return nil, fmt.Errorf("apt simulation failed: %w", e)
		}
		allowed := map[string]bool{}
		for _, p := range installed {
			allowed[p] = true
		}
		for _, line := range strings.Split(string(b), "\n") {
			fields := strings.Fields(line)
			if len(fields) >= 2 && (fields[0] == "Remv" || fields[0] == "Purg") && !allowed[strings.Split(fields[1], ":")[0]] {
				return nil, fmt.Errorf("apt would remove unrelated package %s", fields[1])
			}
		}
	}
	return installed, nil
}

// RestoreSystem removes only the core packages and files created by this installer.
// Shared dependencies and user-requested packages are deliberately retained.
func RestoreSystem(ctx context.Context) error {
	if err := root(); err != nil {
		return err
	}
	if err := CheckRestore(true); err != nil {
		return err
	}
	if err := CheckRuntimeExclusive(ctx, true); err != nil {
		return err
	}
	s, err := loadSnapshot()
	if err != nil {
		return err
	}
	installed, err := purgeCandidates(ctx)
	if err != nil {
		return err
	}
	if len(installed) > 0 {
		if err = run(ctx, "systemctl", "stop", "containerd"); err != nil {
			return err
		}
		if err = run(ctx, "apt-mark", append([]string{"unhold"}, installed...)...); err != nil {
			return err
		}
		if err = run(ctx, "apt-get", append([]string{"purge", "-y", "--no-auto-remove", "--"}, installed...)...); err != nil {
			return err
		}
	}
	if err = EnsureNoMounts([]string{"/var/lib/containerd"}); err != nil {
		return err
	}
	if err = os.RemoveAll("/var/lib/containerd"); err != nil {
		return err
	}
	for _, p := range managedFiles {
		f, ok := s.Files[p]
		if !ok {
			return fmt.Errorf("missing snapshot entry %s", p)
		}
		if f.Exists {
			return fmt.Errorf("refusing unexpected existing baseline %s", p)
		}
		if err = os.Remove(p); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	for key, value := range s.Sysctls {
		allowed := false
		for _, k := range sysctls {
			if k == key {
				allowed = true
			}
		}
		if !allowed || (value != "0" && value != "1") {
			return fmt.Errorf("invalid sysctl snapshot")
		}
		if err = run(ctx, "sysctl", "-w", key+"="+value); err != nil {
			return err
		}
	}
	return nil
}

func RootConfigExisted() bool {
	s, err := loadSnapshot()
	return err != nil || s.RootConfigExists
}

// EnsureNoMounts prevents recursive removal through remaining host mounts.
// CleanRuntimeContainers removes leftover container records in the k8s.io namespace
// left by kubeadm reset on control-plane nodes, which otherwise blocks full restore.
func CleanRuntimeContainers(ctx context.Context) error {
	b, err := exec.CommandContext(ctx, "ctr", "-n", "k8s.io", "containers", "list", "-q").Output()
	if err != nil {
		return fmt.Errorf("list k8s.io containers: %w", err)
	}
	ids := strings.Fields(string(b))
	if len(ids) == 0 {
		return nil
	}
	tasks, _ := exec.CommandContext(ctx, "ctr", "-n", "k8s.io", "tasks", "list", "-q").Output()
	if tids := strings.Fields(string(tasks)); len(tids) > 0 {
		killArgs := append([]string{"-n", "k8s.io", "tasks", "kill"}, tids...)
		_, _ = exec.CommandContext(ctx, "ctr", killArgs...).CombinedOutput()
	}
	rmArgs := append([]string{"-n", "k8s.io", "containers", "rm"}, ids...)
	if out, err := exec.CommandContext(ctx, "ctr", rmArgs...).CombinedOutput(); err != nil {
		return fmt.Errorf("remove k8s.io containers: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// UnmountPaths detaches mounts under managed paths (e.g. Calico's cgroup2 bind mount)
// before those directories are removed.
func UnmountPaths(paths []string) error {
	b, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return err
	}
	decode := strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`)
	var mounts []string
	for _, line := range strings.Split(string(b), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 5 {
			continue
		}
		mount := filepath.Clean(decode.Replace(fields[4]))
		for _, p := range paths {
			if mount == p || strings.HasPrefix(mount, p+"/") {
				mounts = append(mounts, mount)
				break
			}
		}
	}
	sort.Slice(mounts, func(i, j int) bool { return len(mounts[i]) > len(mounts[j]) })
	for _, m := range mounts {
		if err := syscall.Unmount(m, 0); err != nil && !errors.Is(err, syscall.EINVAL) {
			if detached := exec.Command("umount", "-l", m).Run(); detached != nil {
				return fmt.Errorf("unmount %s: %w", m, err)
			}
		}
	}
	return nil
}

func EnsureNoMounts(paths []string) error {
	b, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return err
	}
	decode := strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, "\\")
	for _, line := range strings.Split(string(b), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 5 {
			continue
		}
		mount := filepath.Clean(decode.Replace(fields[4]))
		for _, p := range paths {
			if mount == p || strings.HasPrefix(mount, p+"/") {
				return fmt.Errorf("mounted path remains: %s", mount)
			}
		}
	}
	return nil
}

// CheckRuntimeExclusive refuses full removal when another containerd namespace exists.
func CheckRuntimeExclusive(ctx context.Context, requireEmpty bool) error {
	b, err := exec.CommandContext(ctx, "ctr", "namespaces", "list", "-q").Output()
	if err != nil {
		return fmt.Errorf("inspect containerd namespaces: %w", err)
	}
	for _, ns := range strings.Fields(string(b)) {
		if ns != "k8s.io" {
			return fmt.Errorf("containerd namespace %q exists; full restore refused", ns)
		}
		if requireEmpty {
			c, e := exec.CommandContext(ctx, "ctr", "-n", ns, "containers", "list", "-q").Output()
			if e != nil {
				return e
			}
			if len(strings.TrimSpace(string(c))) > 0 {
				return fmt.Errorf("containerd containers remain; full restore refused")
			}
		}
	}
	return nil
}
