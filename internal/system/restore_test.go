package system

import "testing"

func TestValidateSnapshot(t *testing.T) {
	clean := snapshot{Version: 1, Clean: true, RuntimeClean: true, Files: map[string]savedFile{}, Packages: map[string]string{}}
	if err := validateSnapshot(clean, true); err != nil {
		t.Fatal(err)
	}
	dirty := clean
	dirty.Clean = false
	if validateSnapshot(dirty, false) == nil {
		t.Fatal("accepted existing cluster")
	}
	runtime := clean
	runtime.RuntimeClean = false
	if validateSnapshot(runtime, true) == nil {
		t.Fatal("accepted existing runtime")
	}
	if err := validateSnapshot(runtime, false); err != nil {
		t.Fatal(err)
	}
	packages := clean
	packages.Packages = map[string]string{"containerd": "1"}
	if validateSnapshot(packages, true) == nil {
		t.Fatal("accepted existing package")
	}
	files := clean
	files.Files = map[string]savedFile{"/etc/containerd/config.toml": {Exists: true}}
	if validateSnapshot(files, true) == nil {
		t.Fatal("accepted existing config")
	}
}
