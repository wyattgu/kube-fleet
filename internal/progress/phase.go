package progress

import (
	"bytes"
	"log/slog"
	"regexp"
	"sync"
)

var phase = regexp.MustCompile(`^\[([a-z][a-z0-9-]{0,40})\]`)

// PhaseWriter records only kubeadm phase names. Raw output can contain join credentials.
type PhaseWriter struct {
	mu   sync.Mutex
	buf  []byte
	last string
}

func (w *PhaseWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	n := len(p)
	w.buf = append(w.buf, p...)
	for {
		i := bytes.IndexByte(w.buf, '\n')
		if i < 0 {
			break
		}
		line := w.buf[:i]
		m := phase.FindSubmatch(line)
		if len(m) > 1 && string(m[1]) != w.last {
			w.last = string(m[1])
			slog.Info("kubeadm phase", "phase", w.last)
		}
		w.buf = w.buf[i+1:]
	}
	if len(w.buf) > 65536 {
		w.buf = nil
	}
	return n, nil
}
