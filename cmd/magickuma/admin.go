package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/genebean/magickuma/internal/magic"
)

func clientCommand(ctx context.Context, cmd string, fs *flag.FlagSet, args []string) error {
	origin := fs.String("url", "", "receiver HTTPS origin")
	token := fs.String("token-file", "", "raw bearer token file")
	var manifest, client, socket string
	var all, asJSON bool
	if cmd == "publish" {
		fs.StringVar(&manifest, "manifest", "", "desired-state JSON file")
	} else {
		fs.StringVar(&client, "client", "", "local client details")
		fs.StringVar(&socket, "socket", "", "local admin socket")
		fs.BoolVar(&all, "all", false, "list all local clients")
		fs.BoolVar(&asJSON, "json", false, "print local status as JSON")
	}
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	if all || client != "" || socket != "" || asJSON {
		if *origin != "" || *token != "" || all == (client != "") {
			return usageError("choose local -all or -client, or remote -url and -token-file")
		}
		return localRequest(ctx, cmd, socket, client, "", asJSON, os.Stdout)
	}
	if *origin == "" || *token == "" {
		return usageError("missing -url or -token-file")
	}
	var data []byte
	if cmd == "publish" {
		if manifest == "" {
			return usageError("missing -manifest")
		}
		var err error
		data, err = readManifest(manifest)
		if err != nil {
			return err
		}
	}
	return request(ctx, cmd, *origin, *token, data)
}

func localRequest(ctx context.Context, cmd, socket, client, monitor string, asJSON bool, out io.Writer) error {
	var report magic.Overview
	if err := callAdmin(ctx, cmd, socket, client, monitor, &report); err != nil {
		return err
	}
	if cmd != "status" {
		return nil
	}
	if asJSON {
		return json.NewEncoder(out).Encode(report)
	}
	return printOverview(out, report)
}

// Only status returns a response body. Mutations expect HTTP 204.
func callAdmin(ctx context.Context, cmd, socket, client, monitor string, report *magic.Overview) error {
	if socket == "" {
		socket = magic.SocketPath("/var/lib/magickuma")
	}
	transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", socket)
	}}
	defer transport.CloseIdleConnections()
	h := http.Client{Transport: transport, Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	query := url.Values{"client": {client}, "monitor": {monitor}}
	method := http.MethodPost
	if cmd == "status" {
		method = http.MethodGet
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://localhost/"+cmd+"?"+query.Encode(), nil)
	if err != nil {
		return err
	}
	resp, err := h.Do(req)
	if err != nil {
		return fmt.Errorf("check receiver service, socket and local permissions: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNoContent && cmd != "status" {
		return nil
	}
	if resp.StatusCode != http.StatusOK || cmd != "status" {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return errors.New(resp.Status + " " + strings.TrimSpace(string(b)))
	}
	return json.NewDecoder(resp.Body).Decode(report)
}

func printOverview(out io.Writer, report magic.Overview) error {
	colors := terminalColors(out)
	w := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "CLIENT\tDECLARED\tLAST PUBLICATION (UTC)\tSTATUS")
	names := slices.Sorted(maps.Keys(report.Clients))
	for _, name := range names {
		c := report.Clients[name]
		stamp := "never"
		if !c.LastPublication.IsZero() {
			stamp = c.LastPublication.UTC().Format(time.DateTime)
		}
		var flags []string
		if !c.Enabled {
			flags = append(flags, label(colors, yellow, "PUBLISHING DISABLED"))
		} else if c.Stale {
			flags = append(flags, label(colors, yellow, "STALE"))
		}
		if len(c.Pending) > 0 {
			flags = append(flags, label(colors, red, "RETIREMENT REQUIRED"))
		}
		if len(flags) == 0 {
			flags = append(flags, label(colors, green, "OK"))
		}
		fmt.Fprintf(w, "%s\t%d\t%s\t%s\n", name, c.Declared, stamp, strings.Join(flags, ", "))
	}
	if err := w.Flush(); err != nil {
		return err
	}
	fmt.Fprintf(out, "\nReceiver %s  storage OK=%t  export current=%t\n", report.Version, report.StorageOK, report.Generated)
	if r := report.Reader; r != nil {
		fmt.Fprintf(out, "Reader heartbeat=%t  current input=%t  child starts=%d\n", r.Up, r.Current, r.Starts)
	}
	pending := false
	for _, name := range names {
		for _, id := range slices.Sorted(maps.Keys(report.Clients[name].Pending)) {
			pending = true
			fmt.Fprintf(out, "  %s/%s  %s\n", name, id, report.Clients[name].Pending[id])
		}
	}
	if pending {
		fmt.Fprintln(out, "Confirm the reader loaded the new export. Pause the listed checks in Kuma before running ack-retired.")
	}
	return nil
}
