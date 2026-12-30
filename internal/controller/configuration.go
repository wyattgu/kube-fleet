package controller

import (
	"fmt"
	"kube-fleet/internal/protocol"
	"os"
	"path/filepath"
	"reflect"
)

func (s *Server) Matches(spec protocol.Spec, nodes []protocol.Node) bool {
	if !reflect.DeepEqual(s.s.Spec, spec) {
		return false
	}
	var initial []protocol.Node
	for _, n := range s.s.Nodes {
		if !n.Dynamic {
			initial = append(initial, n.Node)
		}
	}
	return reflect.DeepEqual(initial, nodes)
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

// EnrollmentTokens returns only unused preconfigured node credentials.
func (s *Server) EnrollmentTokens() map[string]string {
	out := map[string]string{}
	for _, n := range s.s.Nodes {
		if !n.Removed && n.Enrollment != "" {
			out[n.Name] = n.Enrollment
		}
	}
	return out
}
