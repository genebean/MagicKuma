package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"slices"

	"github.com/genebean/magickuma/internal/magic"
)

var errUnhealthy = errors.New("receiver needs attention")

func doctor(ctx context.Context, fs *flag.FlagSet, args []string, out io.Writer) error {
	socket := fs.String("socket", "", "receiver administration socket")
	verbose := fs.Bool("verbose", false, "show remediation steps")
	machine := fs.Bool("json", false, "print machine-readable checks")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	var report magic.Overview
	if err := callAdmin(ctx, "status", *socket, "", "", &report); err != nil {
		return err
	}
	return diagnose(report, *verbose, *machine, out)
}

type check struct {
	Name   string `json:"name"`
	OK     bool   `json:"ok"`
	Remedy string `json:"remedy,omitempty"`
}

func diagnose(r magic.Overview, verbose, machine bool, out io.Writer) error {
	var checks []check
	var failure error
	add := func(name string, ok bool, help string) {
		if ok {
			help = ""
		} else {
			failure = errUnhealthy
		}
		checks = append(checks, check{name, ok, help})
	}
	add("Receiver storage", r.StorageOK, "Verify mounts and restore missing records from backup. Do not reinitialize.")
	add("Generated snapshot", r.Generated, "Check free space, export ownership and receiver logs.")
	if r.Reader != nil {
		add("Reader heartbeat", r.Reader.Up, "Check the reader service, runtime directory permissions and AutoKuma credentials.")
		add("Reader generation", r.Reader.Current, "Wait for a refresh, then check reader logs and export permissions.")
	}
	for _, name := range slices.Sorted(maps.Keys(r.Clients)) {
		c := r.Clients[name]
		if c.Enabled {
			add(name+" publication", !c.Stale, "Check the publisher timer, HTTPS route and token.")
		}
		if len(c.Pending) > 0 {
			add(name+" retirement", false, "Inspect status --client "+name+" and pause withdrawn checks in Kuma before acknowledgement.")
		}
	}
	if machine {
		if err := json.NewEncoder(out).Encode(checks); err != nil {
			return err
		}
	} else {
		colors := terminalColors(out)
		for _, c := range checks {
			state := label(colors, green, "OK")
			if !c.OK {
				state = label(colors, red, "FAIL")
			}
			fmt.Fprintln(out, state, c.Name)
			if verbose && !c.OK {
				fmt.Fprintln(out, " ", c.Remedy)
			}
		}
		if r.Reader == nil {
			fmt.Fprintln(out, label(colors, yellow, "SKIP"), "Reader reporting is not configured")
		}
		fmt.Fprintln(out, "Verify check results in Uptime Kuma.")
	}
	return failure
}
