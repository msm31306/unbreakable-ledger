package server

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/msm31306/unbreakable-ledger/internal/disk"
	"github.com/msm31306/unbreakable-ledger/internal/node"
)

// start runs a server on a real folder and returns its address.
func start(t *testing.T) string {
	t.Helper()
	d, err := disk.OpenReal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	n, err := node.Open(d, node.Options{})
	if err != nil {
		t.Fatal(err)
	}
	s, stop, ended := New(n), make(chan struct{}), make(chan struct{})
	go func() {
		s.Run(stop)
		close(ended)
	}()
	web := httptest.NewServer(s.Handler())
	t.Cleanup(func() {
		web.Close()
		close(stop)
		<-ended
		n.Close()
		d.Close()
	})
	return web.URL
}

// call returns the status and body. An empty body means a GET request.
func call(t *testing.T, url, body string) (int, string) {
	t.Helper()
	var resp *http.Response
	var err error
	if body == "" {
		resp, err = http.Get(url)
	} else {
		resp, err = http.Post(url, "application/json", strings.NewReader(body))
	}
	if err != nil {
		t.Error(err)
		return 0, ""
	}
	defer resp.Body.Close()
	answer, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, strings.TrimSpace(string(answer))
}

func TestHTTP(t *testing.T) {
	url := start(t)
	steps := []struct {
		path, body string
		status     int
		answer     string
	}{
		{"/accounts", `{"id":"bank","currency":"USD","may_go_negative":true}`, 200, `{"result":"ok"}`},
		{"/accounts", `{"id":"ana","currency":"USD"}`, 200, `{"result":"ok"}`},
		{"/transfers", `{"id":"p1","from":"bank","to":"ana","amount":500}`, 200, `{"result":"ok"}`},
		{"/transfers", `{"id":"p1","from":"bank","to":"ana","amount":500}`, 200, `{"result":"ok"}`},
		{"/transfers", `{"id":"p1","from":"bank","to":"ana","amount":501}`, 409, `{"result":"id_reused"}`},
		{"/transfers", `{"id":"p2","from":"ana","to":"bank","amount":501}`, 422, `{"result":"insufficient_funds"}`},
		{"/transfers", `{"id":"p3","from":"ana","to":"bank","amount":-1}`, 400, ""},
		{"/transfers", `{"id":"p3","from":"ana","to":"bank","amount":1.5}`, 400, ""},
		{"/transfers", `{"id":"p3","from":"ana","to":"bank","ammount":5}`, 400, ""},
		{"/accounts/ana", "", 200, `{"id":"ana","currency":"USD","balance":500}`},
		{"/accounts/nobody", "", 404, `{"result":"not_found"}`},
		{"/transfers/p2", "", 200, `{"transfer":{"id":"p2","from":"ana","to":"bank","amount":501},"result":"insufficient_funds"}`},
	}
	for _, s := range steps {
		status, answer := call(t, url+s.path, s.body)
		if status != s.status || s.answer != "" && answer != s.answer {
			t.Errorf("%s %s: got %d %s, want %d %s", s.path, s.body, status, answer, s.status, s.answer)
		}
	}
}

func TestManyCustomersAtOnce(t *testing.T) {
	url := start(t)
	call(t, url+"/accounts", `{"id":"bank","currency":"USD","may_go_negative":true}`)
	call(t, url+"/accounts", `{"id":"shop","currency":"USD"}`)
	var wait sync.WaitGroup
	for c := range 20 {
		wait.Add(1)
		go func() {
			defer wait.Done()
			for p := range 20 {
				body := fmt.Sprintf(`{"id":"c%d-p%d","from":"bank","to":"shop","amount":1}`, c, p/2) // each one twice
				if status, answer := call(t, url+"/transfers", body); status != 200 {
					t.Errorf("got %d %s", status, answer)
				}
			}
		}()
	}
	wait.Wait()
	if _, answer := call(t, url+"/accounts/shop", ""); !strings.Contains(answer, `"balance":200`) {
		t.Errorf("got %s", answer)
	}
}
