// Command ledger runs the payment ledger as an HTTP server.
//
//	ledger -data ./data -listen 127.0.0.1:8080
//
// There is no login, so do not open it to the internet as it is.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/msm31306/unbreakable-ledger/internal/disk"
	"github.com/msm31306/unbreakable-ledger/internal/node"
	"github.com/msm31306/unbreakable-ledger/internal/server"
)

func main() {
	data := flag.String("data", "data", "folder for the ledger's files")
	listen := flag.String("listen", "127.0.0.1:8080", "address to listen on")
	flag.Parse()
	if err := run(*data, *listen); err != nil {
		log.Fatal(err)
	}
}

func run(data, listen string) error {
	d, err := disk.OpenReal(data)
	if err != nil {
		return err
	}
	defer d.Close()
	n, err := node.Open(d, node.Options{})
	if err != nil {
		return err
	}
	defer n.Close()

	listener, err := net.Listen("tcp", listen)
	if err != nil {
		return err
	}
	s := server.New(n)
	web := &http.Server{
		Handler:           s.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}
	go web.Serve(listener)
	log.Printf("listening on http://%s with %d blocks", listener.Addr(), n.LastBlock())

	// On Ctrl-C, finish the requests that are in progress and then stop.
	stop := make(chan struct{})
	go func() {
		signals := make(chan os.Signal, 1)
		signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
		<-signals
		limit, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		web.Shutdown(limit)
		close(stop)
	}()
	if err := s.Run(stop); err != nil {
		// Requests that are waiting get a "send it again" answer.
		limit, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		web.Shutdown(limit)
		return fmt.Errorf("stopped to protect the data, start again to recover: %w", err)
	}
	return nil
}
