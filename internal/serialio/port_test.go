package serialio

import (
	"context"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakePort serves canned data, then blocks until closed (like a real port).
type fakePort struct {
	r      io.Reader
	closed chan struct{}
	once   sync.Once
}

func newFakePort(data string) *fakePort {
	return &fakePort{r: strings.NewReader(data), closed: make(chan struct{})}
}

func (p *fakePort) Read(b []byte) (int, error) {
	n, err := p.r.Read(b)
	if err == io.EOF {
		<-p.closed
		return 0, errors.New("closed")
	}
	return n, err
}

func (p *fakePort) Close() error {
	p.once.Do(func() { close(p.closed) })
	return nil
}

func TestRunnerReadsLinesAndStops(t *testing.T) {
	data := "garbage-from-boot\r\n" + strings.Repeat("x", 1000) + "\n1|2|3\r\n4|5|6\n"
	port := newFakePort(data)

	ctx, cancel := context.WithCancel(context.Background())
	var mu sync.Mutex
	var got [][]int
	var states []State

	done := make(chan struct{})
	go func() {
		defer close(done)
		Runner{Open: func(string, int) (io.ReadCloser, error) { return port, nil }}.Run(ctx, "fake", 9600,
			func(v []int) {
				mu.Lock()
				got = append(got, v)
				n := len(got)
				mu.Unlock()
				if n == 2 {
					cancel()
				}
			},
			func(s Status) {
				mu.Lock()
				states = append(states, s.State)
				mu.Unlock()
			})
	}()

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not stop after cancel")
	}

	if len(got) != 2 || got[0][0] != 1 || got[1][2] != 6 {
		t.Fatalf("unexpected values: %v", got)
	}
	want := []State{Connecting, Connected, Disconnected}
	if len(states) != len(want) {
		t.Fatalf("states = %v, want %v", states, want)
	}
	for i := range want {
		if states[i] != want[i] {
			t.Fatalf("states = %v, want %v", states, want)
		}
	}
}

func TestRunnerRetriesAfterOpenFailure(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	attempts := 0
	var mu sync.Mutex
	open := func(string, int) (io.ReadCloser, error) {
		mu.Lock()
		defer mu.Unlock()
		attempts++
		if attempts < 3 {
			return nil, errors.New("no such port")
		}
		return newFakePort("7\n"), nil
	}

	got := make(chan []int, 1)
	go Runner{Open: open, RetryDelay: 10 * time.Millisecond}.Run(ctx, "fake", 9600,
		func(v []int) {
			select {
			case got <- v:
			default:
			}
		},
		func(Status) {})

	select {
	case v := <-got:
		if v[0] != 7 {
			t.Fatalf("got %v", v)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no value after retries")
	}
}

func TestIsBusy(t *testing.T) {
	if IsBusy(errors.New("x")) || IsBusy(nil) {
		t.Fatal("non-busy error reported as busy")
	}
	if _, err := OpenPort("/nonexistent-port", 9600); IsBusy(err) {
		t.Fatal("missing port reported as busy")
	}
}
