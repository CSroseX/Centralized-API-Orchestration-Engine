// Command loadtest sends requests as fast as a fixed number of clients can and
// reports the status mix next to the speed. Latency covers 200s only, so
// rejected requests cannot make the result look good.
package main

import (
	"flag"
	"fmt"
	"io"
	"net/http"
	"slices"
	"sync"
	"time"
)

type result struct {
	status  int // 0 = no response
	latency time.Duration
}

func main() {
	url := flag.String("url", "http://localhost:8080/users", "address to request")
	key := flag.String("key", "sk_test_123", "API key")
	clients := flag.Int("clients", 10, "number of clients sending at the same time")
	duration := flag.Duration("duration", 10*time.Second, "how long to run")
	flag.Parse()

	client := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{MaxIdleConnsPerHost: *clients}}
	perClient := make([][]result, *clients)
	start := time.Now()
	var wg sync.WaitGroup
	for i := range perClient {
		wg.Go(func() {
			for time.Since(start) < *duration {
				perClient[i] = append(perClient[i], send(client, *url, *key))
			}
		})
	}
	wg.Wait()
	elapsed := time.Since(start).Seconds()

	statuses := map[int]int{}
	var ok []time.Duration
	for _, r := range slices.Concat(perClient...) {
		statuses[r.status]++
		if r.status == http.StatusOK {
			ok = append(ok, r.latency)
		}
	}
	fmt.Printf("clients=%d statuses=%v ok/s=%.0f", *clients, statuses, float64(len(ok))/elapsed)
	if len(ok) > 0 {
		slices.Sort(ok)
		at := func(q float64) time.Duration { return ok[int(q*float64(len(ok)-1))].Round(10 * time.Microsecond) }
		fmt.Printf(" p50=%v p95=%v p99=%v", at(.50), at(.95), at(.99))
	}
	fmt.Println()
}

func send(client *http.Client, url, key string) result {
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		panic(err)
	}
	req.Header.Set("X-API-Key", key)
	start := time.Now()
	res, err := client.Do(req)
	if err != nil {
		return result{}
	}
	defer res.Body.Close()
	io.Copy(io.Discard, res.Body)
	return result{res.StatusCode, time.Since(start)}
}
