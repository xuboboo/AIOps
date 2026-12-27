package main

import "testing"

func TestLineTracker(t *testing.T) {
	var l lineTracker
	l.Feed([]byte("echo hel"))
	l.Feed([]byte("\bllo"))
	if got := l.Value(); got != "echo hello" {
		t.Fatalf("typed line = %q", got)
	}
	l.Feed([]byte(" world\x17"))
	if got := l.Value(); got != "echo hello" {
		t.Fatalf("after Ctrl+W = %q", got)
	}
	l.Feed([]byte("\x1b[A\x1b[200~tail\x1b[201~"))
	if got := l.Value(); got != "echo hello tail" {
		t.Fatalf("escape input leaked into line: %q", got)
	}
	l.Feed([]byte("\x03"))
	if got := l.Value(); got != "" {
		t.Fatalf("Ctrl+C did not clear line: %q", got)
	}
	l.Feed([]byte("a\tb"))
	if got := l.Value(); got != "ab" {
		t.Fatalf("tab unexpectedly stayed in line: %q", got)
	}
}

func TestLineTrackerLimit(t *testing.T) {
	var l lineTracker
	for i := 0; i < maxCommandBytes+20; i++ {
		l.Feed([]byte{'a'})
	}
	if !l.TooLong() {
		t.Fatal("long line was not flagged")
	}
	l.Reset()
	if l.Value() != "" || l.TooLong() {
		t.Fatal("reset failed")
	}
}
