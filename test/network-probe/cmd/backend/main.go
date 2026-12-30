// Backend serves the probe API: it queries a Redis value living in another
// namespace and returns the value plus caller-visible topology metadata.
package main

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	"kube-fleet/test/network-probe/internal/redisresp"
)

type payload struct {
	OK        bool   `json:"ok"`
	Key       string `json:"key"`
	Value     string `json:"value,omitempty"`
	Pod       string `json:"pod"`
	Node      string `json:"node"`
	RedisAddr string `json:"redisAddr"`
	ElapsedMS int64  `json:"elapsedMs"`
	Time      string `json:"time"`
	Error     string `json:"error,omitempty"`
}

func env(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func main() {
	listen := env("LISTEN_ADDR", ":8080")
	redisAddr := env("REDIS_ADDR", "redis.probe-redis.svc.cluster.local:6379")
	redisKey := env("REDIS_KEY", "probe:value")
	redisPass := os.Getenv("REDIS_PASSWORD")
	pod := env("POD_NAME", "unknown")
	node := env("NODE_NAME", "unknown")

	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok", "pod": pod, "node": node})
	})
	mux.HandleFunc("/value", func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		resp := payload{
			Key:       redisKey,
			Pod:       pod,
			Node:      node,
			RedisAddr: redisAddr,
			Time:      time.Now().UTC().Format(time.RFC3339),
		}
		client, err := redisresp.Dial(redisAddr, 2*time.Second)
		if err == nil {
			err = client.Auth(redisPass)
		}
		var value string
		if err == nil {
			switch r.Method {
			case http.MethodGet:
				value, err = client.Get(redisKey)
			case http.MethodPost:
				body, e := io.ReadAll(io.LimitReader(r.Body, 4096))
				if e != nil {
					err = e
				} else if len(body) == 0 {
					err = errors.New("empty request body for SET")
				} else {
					_, err = client.Set(redisKey, string(body))
					if err == nil {
						value = string(body)
					}
				}
			default:
				err = errors.New("method not allowed")
			}
		}
		if client != nil {
			_ = client.Close()
		}
		resp.ElapsedMS = time.Since(start).Milliseconds()
		if err != nil {
			resp.Error = err.Error()
			code := http.StatusInternalServerError
			if errors.Is(err, redisresp.ErrNil) {
				code = http.StatusNotFound
			} else if resp.Error == "method not allowed" {
				code = http.StatusMethodNotAllowed
			}
			writeJSON(w, code, resp)
			return
		}
		resp.OK = true
		resp.Value = value
		writeJSON(w, http.StatusOK, resp)
	})

	srv := &http.Server{
		Addr:              listen,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}
	log.Printf("probe-backend listening on %s (redis=%s key=%s pod=%s node=%s)", listen, redisAddr, redisKey, pod, node)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}
