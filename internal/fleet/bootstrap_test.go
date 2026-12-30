package fleet

import (
	"bytes"
	"encoding/base64"
	"os/exec"
	"testing"
)

func TestRenderBootstrap(t *testing.T) {
	files := map[string][]byte{NodePath: []byte("name: master2\n"), bootstrapDir + "/node.token": []byte("secret"), "/usr/local/sbin/kube-fleet-download": []byte(downloadScript), unitDir + "/kube-fleet-node.service": []byte(nodeUnit)}
	script := renderBootstrap(files)
	if bytes.Contains(script, []byte("secret")) || !bytes.Contains(script, []byte(base64.StdEncoding.EncodeToString([]byte("secret")))) {
		t.Fatal("unexpected token encoding")
	}
	cmd := exec.Command("bash", "-n")
	cmd.Stdin = bytes.NewReader(script)
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, b)
	}
}
