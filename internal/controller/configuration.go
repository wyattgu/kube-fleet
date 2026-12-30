package controller

import (
	"fmt"
	"kube-fleet/internal/protocol"
	"os"
	"path/filepath"
	"reflect"
)

func (s *Server) Matches(spec protocol.Spec, nodes []protocol.Node) bool {
	if !reflect.DeepEqual(s.s.Spec, spec) || len(s.s.Nodes) != len(nodes) {
		return false
	}
	for i, n := range nodes {
		if s.s.Nodes[i].Node != n {
			return false
		}
	}
	return true
}

// ExportEnrollmentFiles writes one-time credentials for distribution over a trusted channel.
func (s *Server) ExportEnrollmentFiles() error {
	dir := filepath.Join(s.dir, "enrollment")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	for _, n := range s.s.Nodes {
		if n.Enrollment == "" {
			continue
		}
		if err := write(filepath.Join(dir, n.Name+".token"), []byte(n.Enrollment+"\n")); err != nil {
			return fmt.Errorf("export enrollment: %w", err)
		}
	}
	return nil
}
