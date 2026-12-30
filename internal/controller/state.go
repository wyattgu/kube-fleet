package controller

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

// Lock protects offline administration against a running controller.
func Lock(dir string) (func(), error) {
	f, err := os.OpenFile(filepath.Join(dir, "controller.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, fmt.Errorf("controller state is in use")
	}
	return func() { _ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN); _ = f.Close() }, nil
}
func Status(dir string) ([]Job, error) {
	b, err := os.ReadFile(filepath.Join(dir, "state.json"))
	if err != nil {
		return nil, err
	}
	var state State
	if err = json.Unmarshal(b, &state); err != nil {
		return nil, err
	}
	all := append(append(append([]Job{}, state.SystemJobs...), state.Jobs...), state.UninstallJobs...)
	jobs := make([]Job, len(all))
	for i, j := range all {
		jobs[i] = j
		jobs[i].Task.Token = ""
		jobs[i].Task.CertKey = ""
	}
	return jobs, nil
}
