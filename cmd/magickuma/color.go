package main

import (
	"io"
	"os"
)

const (
	green  = "\033[32m"
	yellow = "\033[33m"
	red    = "\033[31m"
)

// Restrict styling to human-readable output on terminal-like devices.
func terminalColors(out io.Writer) bool {
	f, ok := out.(*os.File)
	_, disabled := os.LookupEnv("NO_COLOR")
	term := os.Getenv("TERM")
	if !ok || disabled || term == "" || term == "dumb" {
		return false
	}
	info, err := f.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}

func label(enabled bool, color, text string) string {
	if !enabled {
		return text
	}
	return color + text + "\033[0m"
}
