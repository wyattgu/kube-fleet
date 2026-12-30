package kubeconfig

import (
	"os"
	"path/filepath"
	"testing"
)

func TestInstallPreservesExisting(t *testing.T) {
	d := t.TempDir()
	src := filepath.Join(d, "admin.conf")
	dest := filepath.Join(d, ".kube", "config")
	if err := os.WriteFile(src, []byte("first"), 0600); err != nil {
		t.Fatal(err)
	}
	installed, err := Install(src, dest)
	if err != nil || !installed {
		t.Fatalf("%v %v", installed, err)
	}
	st, err := os.Stat(dest)
	if err != nil || st.Mode().Perm() != 0600 {
		t.Fatal("unsafe permissions")
	}
	os.WriteFile(src, []byte("second"), 0600)
	installed, err = Install(src, dest)
	if err != nil || installed {
		t.Fatalf("%v %v", installed, err)
	}
	b, _ := os.ReadFile(dest)
	if string(b) != "first" {
		t.Fatal("existing config overwritten")
	}
}
