package fleet

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestParseResidualDays(t *testing.T) {
	cases := []struct {
		in   string
		want int
		ok   bool
	}{
		{"364d", 364, true},
		{"9y", 3285, true},
		{"11m", 330, true},
		{"23h", 0, true},
		{"<invalid>", 0, false},
	}
	for _, tc := range cases {
		got, ok := parseResidualDays(tc.in)
		if got != tc.want || ok != tc.ok {
			t.Errorf("parseResidualDays(%q) = (%d,%v), want (%d,%v)", tc.in, got, ok, tc.want, tc.ok)
		}
	}
}

func TestPodHealthy(t *testing.T) {
	ready := kubePod{}
	ready.Status.Phase = "Running"
	cs := struct {
		Ready bool `json:"ready"`
		State struct {
			Waiting *struct {
				Reason  string `json:"reason"`
				Message string `json:"message"`
			} `json:"waiting"`
		} `json:"state"`
	}{Ready: true}
	ready.Status.ContainerStatuses = append(ready.Status.ContainerStatuses, cs)
	if !podHealthy(ready) {
		t.Fatal("expected ready pod to be healthy")
	}
	ready.Status.ContainerStatuses[0].Ready = false
	if podHealthy(ready) {
		t.Fatal("expected unready container to be unhealthy")
	}
	ready.Status.Phase = "Succeeded"
	if !podHealthy(ready) {
		t.Fatal("expected succeeded pod to be healthy")
	}
	ready.Status.Phase = "Pending"
	if podHealthy(ready) {
		t.Fatal("expected pending pod to be unhealthy")
	}
}

func TestFinishReportAndJSON(t *testing.T) {
	r := StatusReport{Checks: []Check{
		{"Configuration", "OK", "ok"},
		{"Nodes", "FAIL", "not ready"},
		{"Certificates", "WARN", "30d"},
	}}
	finishReport(&r)
	if r.Summary.OK != 1 || r.Summary.Warn != 1 || r.Summary.Fail != 1 || r.Summary.Healthy {
		t.Fatalf("unexpected summary: %+v", r.Summary)
	}
	var buf bytes.Buffer
	if err := writeStatus(&buf, r, true); err != nil {
		t.Fatal(err)
	}
	var decoded StatusReport
	if err := json.Unmarshal(buf.Bytes(), &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.Summary.Fail != 1 || len(decoded.Checks) != 3 {
		t.Fatalf("unexpected JSON report: %+v", decoded)
	}
	buf.Reset()
	if err := writeStatus(&buf, r, false); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "Summary: OK=1 WARN=1 FAIL=1 healthy=false") {
		t.Fatalf("unexpected text output:\n%s", buf.String())
	}
}
