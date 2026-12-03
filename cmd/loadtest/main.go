// Command loadtest measures gateway latency and throughput at a fixed concurrency.
// Point it at a gateway whose route uses a zero-latency mock provider to measure
// the gateway's own overhead, which is the number that matters for a proxy.
package main

import (
	"bytes"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"sync"
	"time"
)

func main() {
	url := flag.String("url", "http://localhost:8080/v1/chat/completions", "endpoint")
	key := flag.String("key", os.Getenv("SWITCHYARD_KEY"), "API key")
	model := flag.String("model", "bench", "model alias")
	conc := flag.Int("c", 50, "concurrent workers")
	dur := flag.Duration("d", 10*time.Second, "test duration")
	flag.Parse()

	body := []byte(fmt.Sprintf(`{"model":%q,"messages":[{"role":"user","content":"benchmark payload with a few words"}]}`, *model))
	client := &http.Client{Transport: &http.Transport{MaxIdleConnsPerHost: *conc}}

	var mu sync.Mutex
	var lat []time.Duration
	errs := 0
	deadline := time.Now().Add(*dur)
	var wg sync.WaitGroup
	for range *conc {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var local []time.Duration
			bad := 0
			for time.Now().Before(deadline) {
				req, _ := http.NewRequest("POST", *url, bytes.NewReader(body))
				req.Header.Set("Authorization", "Bearer "+*key)
				t0 := time.Now()
				resp, err := client.Do(req)
				if err != nil {
					bad++
					continue
				}
				io.Copy(io.Discard, resp.Body)
				resp.Body.Close()
				if resp.StatusCode != 200 {
					bad++
					continue
				}
				local = append(local, time.Since(t0))
			}
			mu.Lock()
			lat = append(lat, local...)
			errs += bad
			mu.Unlock()
		}()
	}
	wg.Wait()

	if len(lat) == 0 {
		fmt.Fprintf(os.Stderr, "no successful requests (%d errors)\n", errs)
		os.Exit(1)
	}
	slices.Sort(lat)
	pct := func(p float64) time.Duration { return lat[int(float64(len(lat)-1)*p)] }
	fmt.Printf("requests  %d ok, %d errors, %.0f req/s\n", len(lat), errs, float64(len(lat))/dur.Seconds())
	fmt.Printf("latency   p50 %v  p90 %v  p99 %v  max %v\n",
		pct(.50).Round(time.Microsecond), pct(.90).Round(time.Microsecond), pct(.99).Round(time.Microsecond), lat[len(lat)-1].Round(time.Microsecond))
}
