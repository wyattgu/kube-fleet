// Client periodically calls the probe API through the front-end Nginx and
// prints the Redis value returned by the cross-namespace chain:
// client -> nginx(frontend ns) -> golang backend(backend ns) -> redis(redis ns).
//
// It can run inside the cluster as a Deployment or locally against the
// Nginx NodePort / public IP.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strings"
	"time"
)

type result struct {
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

func main() {
	url := flag.String("url", "http://frontend.probe-frontend.svc.cluster.local/api/value", "probe API URL")
	interval := flag.Duration("interval", 5*time.Second, "request interval")
	count := flag.Int("count", 0, "number of requests (0 = forever)")
	timeout := flag.Duration("timeout", 3*time.Second, "per-request timeout")
	setValue := flag.String("set-value", "", "optional value to SET via POST before polling")
	flag.Parse()

	httpClient := &http.Client{Timeout: *timeout}

	if *setValue != "" {
		req, err := http.NewRequest(http.MethodPost, *url, strings.NewReader(*setValue))
		if err == nil {
			resp, e := httpClient.Do(req)
			if e != nil {
				log.Fatalf("SET %s: %v", *url, e)
			}
			_, _ = io.Copy(io.Discard, resp.Body)
			_ = resp.Body.Close()
			fmt.Printf("SET value=%q http=%d\n", *setValue, resp.StatusCode)
		} else {
			log.Fatalf("build SET request: %v", err)
		}
	}

	log.Printf("probe-client started url=%s interval=%s count=%d", *url, *interval, *count)
	if *count == 0 {
		// In long-running mode wait briefly for the upstream chain to become ready
		// so startup races with nginx/redis do not look like network failures.
		deadline := time.Now().Add(30 * time.Second)
		for {
			resp, err := httpClient.Get(*url)
			if err == nil {
				_, _ = io.Copy(io.Discard, resp.Body)
				_ = resp.Body.Close()
				if resp.StatusCode == http.StatusOK {
					break
				}
			}
			if time.Now().After(deadline) {
				log.Printf("warning: upstream not ready after 30s: %v", err)
				break
			}
			time.Sleep(500 * time.Millisecond)
		}
	}
	total, failed := 0, 0
	var sumMS int64
	for *count == 0 || total < *count {
		total++
		start := time.Now()
		code, r, err := fetch(httpClient, *url)
		elapsedMS := time.Since(start).Milliseconds()
		if err != nil || !r.OK || code != http.StatusOK {
			failed++
			fmt.Printf("[%s] FAIL http=%d elapsed=%dms value=%q backend=%s/%s err=%s\n",
				time.Now().Format(time.RFC3339), code, elapsedMS, r.Value, r.Node, r.Pod, firstNonEmpty(r.Error, fmt.Sprint(err)))
		} else {
			sumMS += elapsedMS
			fmt.Printf("[%s] OK   http=%d elapsed=%dms value=%q backend=%s/%s redis=%s\n",
				time.Now().Format(time.RFC3339), code, elapsedMS, r.Value, r.Node, r.Pod, r.RedisAddr)
		}
		if *count > 0 && total >= *count {
			break
		}
		time.Sleep(*interval)
	}
	fmt.Printf("SUMMARY total=%d success=%d failed=%d avgElapsedMs=%d\n",
		total, total-failed, failed, avg(sumMS, total-failed))
	if failed > 0 {
		os.Exit(1)
	}
}

func fetch(client *http.Client, url string) (int, result, error) {
	var r result
	resp, err := client.Get(url)
	if err != nil {
		return 0, r, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return resp.StatusCode, r, err
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return resp.StatusCode, r, fmt.Errorf("invalid JSON: %w (%s)", err, strings.TrimSpace(string(b)))
	}
	return resp.StatusCode, r, nil
}

func avg(sum int64, n int) int64 {
	if n <= 0 {
		return 0
	}
	return sum / int64(n)
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" && v != "<nil>" {
			return v
		}
	}
	return ""
}
