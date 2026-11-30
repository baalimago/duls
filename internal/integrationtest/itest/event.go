package itest

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"testing"
)

// Cut is a context a test ends at the moment it chooses, with the cause it
// names: context.DeadlineExceeded reads as a spent deadline and
// context.Canceled as an interrupt, so a test cuts a run on an event, not
// after a stretch of real time (architecture/testing.md).
type Cut struct {
	context.Context
	cause error
	once  sync.Once
	done  chan struct{}
}

// NewCut returns a context that ends with cause when End is called.
func NewCut(cause error) *Cut {
	return &Cut{Context: context.Background(), cause: cause, done: make(chan struct{})}
}

func (c *Cut) Done() <-chan struct{} { return c.done }

func (c *Cut) Err() error {
	select {
	case <-c.done:
		return c.cause
	default:
		return nil
	}
}

// End ends the context; a second End does nothing.
func (c *Cut) End() { c.once.Do(func() { close(c.done) }) }

// Started makes a FIFO that a stand-in's snippet writes a line to when it
// starts, and returns the shell line that writes it and a channel closed once
// a line has arrived. The reader holds the FIFO open read-write, so no writer
// waits on open, and it is closed when the test ends.
func Started(t *testing.T) (string, <-chan struct{}) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "started")
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Fatal(err)
	}
	fifo, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = fifo.Close() })
	started := make(chan struct{})
	go func() {
		if n, _ := fifo.Read(make([]byte, 1)); n > 0 {
			close(started)
		}
	}()
	return "echo started > '" + path + "'; ", started
}
