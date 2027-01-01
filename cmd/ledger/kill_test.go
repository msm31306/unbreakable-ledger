package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"math/rand"
	"net/http"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

var addressPattern = regexp.MustCompile(`http://[0-9.:]+`)

// startProgram runs the real program and waits until it prints its address.
func startProgram(t *testing.T, program, data string) (*exec.Cmd, string) {
	t.Helper()
	cmd := exec.Command(program, "-data", data, "-listen", "127.0.0.1:0")
	output, err := cmd.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	line, _ := bufio.NewReader(output).ReadString('\n')
	address := addressPattern.FindString(line)
	if address == "" {
		t.Fatalf("the server did not start: %s", line)
	}
	return cmd, address
}

func post(url, body string) bool {
	resp, err := http.Post(url, "application/json", strings.NewReader(body))
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

// TestKill kills the real program with kill -9 while customers are paying, and
// checks that every confirmed payment is there after a restart.
func TestKill(t *testing.T) {
	dir := t.TempDir()
	program := filepath.Join(dir, "ledger")
	if output, err := exec.Command("go", "build", "-o", program, ".").CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, output)
	}
	data := filepath.Join(dir, "data")

	confirmed := []string{}
	for round := range 8 {
		server, url := startProgram(t, program, data)
		post(url+"/accounts", `{"id":"bank","currency":"USD","may_go_negative":true}`)
		post(url+"/accounts", `{"id":"shop","currency":"USD"}`)

		var lock sync.Mutex
		var wait sync.WaitGroup
		for c := range 16 {
			wait.Add(1)
			go func() {
				defer wait.Done()
				for p := 0; ; p++ {
					id := fmt.Sprintf("r%d-c%d-p%d", round, c, p)
					if !post(url+"/transfers", fmt.Sprintf(`{"id":%q,"from":"bank","to":"shop","amount":1}`, id)) {
						return // the server is dead
					}
					lock.Lock()
					confirmed = append(confirmed, id)
					lock.Unlock()
				}
			}()
		}
		time.Sleep(time.Duration(100+rand.Intn(200)) * time.Millisecond)
		server.Process.Kill() // SIGKILL: the program gets no chance to clean up
		server.Wait()
		wait.Wait()
	}

	server, url := startProgram(t, program, data)
	defer func() {
		server.Process.Kill()
		server.Wait()
	}()
	for _, id := range confirmed {
		resp, err := http.Get(url + "/transfers/" + id)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Errorf("payment %s was confirmed and is gone", id)
		}
	}
	resp, err := http.Get(url + "/accounts/shop")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var shop struct{ Balance int }
	json.NewDecoder(resp.Body).Decode(&shop)
	// Payments in flight during a kill may have been saved without an answer.
	if most := len(confirmed) + 8*16; shop.Balance < len(confirmed) || shop.Balance > most {
		t.Errorf("the shop has %d, want %d to %d", shop.Balance, len(confirmed), most)
	}
	t.Logf("%d confirmed payments survived 8 kills", len(confirmed))
}
