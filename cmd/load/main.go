// Command load measures a running ledger server with many customers at once.
//
//	load -url http://127.0.0.1:8080 -customers 64 -seconds 10
package main

import (
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"slices"
	"strings"
	"time"
)

func main() {
	url := flag.String("url", "http://127.0.0.1:8080", "address of the server")
	customers := flag.Int("customers", 64, "how many customers pay at the same time")
	seconds := flag.Int("seconds", 10, "how long to measure")
	flag.Parse()

	client := &http.Client{Transport: &http.Transport{MaxIdleConnsPerHost: *customers}}
	send := func(path, body string) {
		resp, err := client.Post(*url+path, "application/json", strings.NewReader(body))
		if err != nil {
			log.Fatal(err)
		}
		io.Copy(io.Discard, resp.Body) // needed to reuse the connection
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			log.Fatalf("%s: %s", path, resp.Status)
		}
	}
	send("/accounts", `{"id":"bank","currency":"USD","may_go_negative":true}`)
	send("/accounts", `{"id":"shop","currency":"USD"}`)

	run := time.Now().UnixNano() // keeps payment IDs different between runs
	start := time.Now()
	end := start.Add(time.Duration(*seconds) * time.Second)
	results := make(chan []time.Duration)
	for c := range *customers {
		go func() {
			times := []time.Duration{}
			for p := 0; time.Now().Before(end); p++ {
				sent := time.Now()
				send("/transfers", fmt.Sprintf(`{"id":"%d-%d-%d","from":"bank","to":"shop","amount":1}`, run, c, p))
				times = append(times, time.Since(sent))
			}
			results <- times
		}()
	}
	all := []time.Duration{}
	for range *customers {
		all = append(all, <-results...)
	}
	took := time.Since(start).Seconds()
	slices.Sort(all)
	at := func(percent int) time.Duration {
		return all[(len(all)-1)*percent/100].Round(10 * time.Microsecond)
	}
	fmt.Printf("%d customers: %.0f payments per second, half within %v, 99%% within %v\n",
		*customers, float64(len(all))/took, at(50), at(99))
}
