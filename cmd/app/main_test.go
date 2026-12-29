package main

import (
	"net"
	"os/exec"
	"testing"
	"time"
)

func TestHealthcheck(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	if err := healthcheck(address, address); err != nil {
		t.Error(err)
	}
	_ = listener.Close()
	if err := healthcheck(address); err == nil {
		t.Error("no error without a listener")
	}
}

func TestCertificateInterval(t *testing.T) {
	if got, err := certificateInterval(); got != time.Minute || err != nil {
		t.Errorf("default: %v, %v", got, err)
	}
	for value, want := range map[string]time.Duration{"2s": 2 * time.Second, "0s": 0, "x": 0} {
		t.Setenv("CERT_INTERVAL", value)
		if got, err := certificateInterval(); got != want || (err != nil) != (want == 0) {
			t.Errorf("%q: %v, %v", value, got, err)
		}
	}
}

func TestStopAll(t *testing.T) {
	stopped := make(chan string, 2)
	normal, err := start("normal", exec.Command("sleep", "60"), stopped)
	if err != nil {
		t.Fatal(err)
	}
	// This program ignores the stop signal.
	stubborn, err := start("stubborn", exec.Command("sh", "-c", `trap "" TERM; while :; do sleep 0.1; done`), stopped)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond) // sh must set the trap first.
	begin := time.Now()
	stopAll([]*program{stubborn, normal}, 500*time.Millisecond)
	if took := time.Since(begin); took < 400*time.Millisecond || took > 5*time.Second {
		t.Errorf("took %v", took)
	}
	if len(stopped) != 2 {
		// The goroutines report after they close done.
		time.Sleep(200 * time.Millisecond)
	}
	if len(stopped) != 2 {
		t.Errorf("%d programs stopped", len(stopped))
	}
	stopAll([]*program{normal}, time.Second) // A second stop does nothing.

	if _, err := start("missing", exec.Command("/does/not/exist"), stopped); err == nil {
		t.Error("no error for a missing program")
	}
}
