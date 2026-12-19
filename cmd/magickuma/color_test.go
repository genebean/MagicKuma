package main

import (
	"bytes"
	"os"
	"testing"
)

func TestTerminalLabels(t *testing.T) {
	t.Setenv("TERM", "xterm-256color")
	var b bytes.Buffer
	if terminalColors(&b) || label(false, red, "FAIL") != "FAIL" || label(true, green, "OK") != "\033[32mOK\033[0m" {
		t.Fatal("incorrect terminal styling")
	}
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer read.Close()
	defer write.Close()
	if terminalColors(write) {
		t.Fatal("colored a pipe")
	}
	t.Setenv("NO_COLOR", "1")
	if terminalColors(os.Stdout) {
		t.Fatal("ignored NO_COLOR")
	}
}
