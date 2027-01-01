// Package server offers the ledger over HTTP.
package server

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/msm31306/unbreakable-ledger/internal/ledger"
	"github.com/msm31306/unbreakable-ledger/internal/node"
)

// maxGroup is how many payments share one save at most.
const maxGroup = 512

// Server passes requests from many HTTP goroutines to one goroutine, which is
// the only one that touches the node.
//
// That goroutine saves everything that is waiting in one go. While the drive is
// busy, new payments queue up and form the next group, so groups grow by
// themselves when the server is busy.
type Server struct {
	node *node.Node
	jobs chan job
	done chan struct{} // closed when the loop ends
	err  error         // why it ended; read only after done is closed
}

// job is one request: either a command, or a function that reads.
type job struct {
	command ledger.Command
	read    func(*node.Node)
	answer  chan ledger.Code // has room for one answer, so the loop never waits
}

func New(n *node.Node) *Server {
	return &Server{node: n, jobs: make(chan job, maxGroup), done: make(chan struct{})}
}

// Run processes requests until stop is closed or the disk fails. After a disk
// failure the program should exit and start again, which runs the recovery.
func (s *Server) Run(stop <-chan struct{}) error {
	defer close(s.done)
	for {
		select {
		case <-stop:
			return nil
		case first := <-s.jobs:
			if err := s.process(s.collect(first)); err != nil {
				s.err = err
				return err
			}
		}
	}
}

// collect takes everything that is already waiting, without waiting for more.
func (s *Server) collect(first job) []job {
	group := []job{first}
	for len(group) < maxGroup {
		select {
		case j := <-s.jobs:
			group = append(group, j)
		default:
			return group
		}
	}
	return group
}

func (s *Server) process(group []job) error {
	commands, writers := []ledger.Command{}, []job{}
	for _, j := range group {
		if j.read == nil {
			commands = append(commands, j.command)
			writers = append(writers, j)
		}
	}
	if len(commands) > 0 {
		answers, err := s.node.Submit(commands)
		if err != nil {
			return err // nobody gets an answer, so everybody will retry
		}
		for i, j := range writers {
			j.answer <- answers[i]
		}
	}
	for _, j := range group {
		if j.read != nil {
			j.read(s.node)
			j.answer <- ledger.OK
		}
	}
	return s.node.Stopped()
}

var errUnavailable = errors.New("the server is stopping; send the same request again")

// do hands a job to the loop and waits for the answer.
func (s *Server) do(j job) (ledger.Code, error) {
	j.answer = make(chan ledger.Code, 1)
	select {
	case s.jobs <- j:
	case <-s.done:
		return "", errUnavailable
	}
	select {
	case code := <-j.answer:
		return code, nil
	case <-s.done:
		// The loop may have answered just before it ended.
		select {
		case code := <-j.answer:
			return code, nil
		default:
			return "", errUnavailable
		}
	}
}

// Handler returns the HTTP routes.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /accounts", s.openAccount)
	mux.HandleFunc("GET /accounts/{id}", s.getAccount)
	mux.HandleFunc("POST /transfers", s.createTransfer)
	mux.HandleFunc("GET /transfers/{id}", s.getTransfer)
	return mux
}

func (s *Server) openAccount(w http.ResponseWriter, r *http.Request) {
	var a ledger.Account
	if readJSON(w, r, &a) {
		s.submit(w, ledger.Command{OpenAccount: &a})
	}
}

func (s *Server) createTransfer(w http.ResponseWriter, r *http.Request) {
	var t ledger.Transfer
	if readJSON(w, r, &t) {
		s.submit(w, ledger.Command{Transfer: &t})
	}
}

func (s *Server) submit(w http.ResponseWriter, c ledger.Command) {
	if err := ledger.Validate(c); err != nil {
		writeJSON(w, http.StatusBadRequest, reply{Result: ledger.Invalid, Message: err.Error()})
		return
	}
	code, err := s.do(job{command: c})
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, reply{Result: "unavailable", Message: err.Error()})
		return
	}
	status := http.StatusUnprocessableEntity
	switch code {
	case ledger.OK:
		status = http.StatusOK
	case ledger.IDReused:
		status = http.StatusConflict
	}
	writeJSON(w, status, reply{Result: code})
}

func (s *Server) getAccount(w http.ResponseWriter, r *http.Request) {
	get(s, w, r.PathValue("id"), (*node.Node).Account)
}

func (s *Server) getTransfer(w http.ResponseWriter, r *http.Request) {
	get(s, w, r.PathValue("id"), (*node.Node).Transfer)
}

// get looks something up by ID. T is the type of what is found.
func get[T any](s *Server, w http.ResponseWriter, id string, find func(*node.Node, string) (T, bool)) {
	var value T
	var found bool
	_, err := s.do(job{read: func(n *node.Node) { value, found = find(n, id) }})
	switch {
	case err != nil:
		writeJSON(w, http.StatusServiceUnavailable, reply{Result: "unavailable", Message: err.Error()})
	case !found:
		writeJSON(w, http.StatusNotFound, reply{Result: "not_found"})
	default:
		writeJSON(w, http.StatusOK, value)
	}
}

type reply struct {
	Result  ledger.Code `json:"result"`
	Message string      `json:"message,omitempty"`
}

func readJSON(w http.ResponseWriter, r *http.Request, into any) bool {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	d.DisallowUnknownFields() // a misspelled field should not be ignored
	if err := d.Decode(into); err != nil {
		writeJSON(w, http.StatusBadRequest, reply{Result: ledger.Invalid, Message: err.Error()})
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(value) // an error here means the customer hung up
}
