package main

import (
	"os"
	"testing"
	"time"
)

func TestWatchStdinStopsOnEOF(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	stopped := make(chan struct{})
	go watchStdin(r, func() { close(stopped) })

	if _, err := w.Write([]byte("ignored input\n")); err != nil {
		t.Fatal(err)
	}
	select {
	case <-stopped:
		t.Fatal("stopped before EOF")
	case <-time.After(50 * time.Millisecond):
	}
	w.Close() // parent died: write end closed
	select {
	case <-stopped:
	case <-time.After(2 * time.Second):
		t.Fatal("not stopped after EOF")
	}
}
