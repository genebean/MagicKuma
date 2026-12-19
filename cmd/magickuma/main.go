package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/genebean/magickuma/internal/magic"
)

const usage = `magickuma - Distributed, declarative monitoring for Uptime Kuma

  doctor         [-socket PATH] [-verbose] [-json]
  init           -config FILE (first installation or legacy upgrade)
  serve          -config FILE
  publish        -url HTTPS_ORIGIN -token-file FILE -manifest FILE
  validate       -manifest FILE | -config FILE
  status         -url HTTPS_ORIGIN -token-file FILE
  status         -all | -client ID [-socket PATH] [-json]
  token generate -token-file NEW_FILE -hash-file NEW_FILE
  inspect        -config FILE -client ID                      (server stopped)
  decommission   -client ID [-socket PATH | -config FILE]
  ack-retired    -client ID -monitor ID [-socket PATH | -config FILE]
  run-autokuma   -snapshot FILE -program AUTOKUMA -work-dir DIR
  version

Exit 0 indicates success, 1 an operational failure, 2 a usage error,
and 3 a rejected publication or invalid manifest.
`

var errRejected = errors.New("publication rejected")

type usageError string

func (e usageError) Error() string { return string(e) }

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stderr, nil)))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	os.Exit(exitCode(run(ctx, os.Args[1:])))
}

func exitCode(err error) int {
	if err == nil || errors.Is(err, flag.ErrHelp) {
		return 0
	}
	fmt.Fprintln(os.Stderr, err)
	var u usageError
	if errors.As(err, &u) {
		return 2
	}
	if errors.Is(err, errRejected) {
		return 3
	}
	return 1
}

func run(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return usageError(usage)
	}
	cmd, args := args[0], args[1:]
	fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
	switch cmd {
	case "help", "-h", "--help":
		fmt.Print(usage)
		return nil
	case "version":
		fmt.Println(magic.Version)
		return nil
	case "doctor":
		return doctor(ctx, fs, args, os.Stdout)
	case "publish", "status":
		return clientCommand(ctx, cmd, fs, args)
	case "validate":
		return validateCommand(fs, args)
	case "init", "serve", "inspect", "decommission", "ack-retired":
		return serverCommand(ctx, cmd, fs, args)
	case "token":
		if len(args) == 0 || args[0] != "generate" {
			return usageError(usage)
		}
		token := fs.String("token-file", "", "new private token file")
		hash := fs.String("hash-file", "", "new server hash file")
		if err := parseFlags(fs, args[1:]); err != nil {
			return err
		}
		if *token == "" || *hash == "" {
			return usageError("supply -token-file and -hash-file")
		}
		return generate(*token, *hash)
	case "run-autokuma":
		snapshot := fs.String("snapshot", "", "generated snapshot")
		program := fs.String("program", "", "AutoKuma executable")
		work := fs.String("work-dir", "", "private directory for immutable process inputs")
		if err := parseFlags(fs, args); err != nil {
			return err
		}
		if *snapshot == "" || *program == "" || *work == "" {
			return usageError("supply -snapshot, -program and -work-dir")
		}
		return magic.RunAutoKuma(ctx, *snapshot, *program, *work)
	default:
		return usageError(usage)
	}
}

func parseFlags(fs *flag.FlagSet, args []string) error {
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return err
		}
		return usageError(err.Error())
	}
	if fs.NArg() != 0 {
		return usageError(usage)
	}
	return nil
}

func readManifest(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, magic.MaxBody+1))
	if err != nil {
		return nil, err
	}
	if err := magic.ValidateOffline(data); err != nil {
		return nil, errors.Join(errRejected, err)
	}
	return data, nil
}

func validateCommand(fs *flag.FlagSet, args []string) error {
	manifest := fs.String("manifest", "", "client snapshot")
	config := fs.String("config", "", "server JSON and policy impact")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	if (*manifest == "") == (*config == "") {
		return usageError("choose -manifest or -config")
	}
	if *manifest != "" {
		_, err := readManifest(*manifest)
		return err
	}
	c, err := magic.Load(*config)
	if err != nil {
		return err
	}
	fmt.Println("Configuration valid.")
	changes, err := magic.Preview(c)
	if err != nil {
		return fmt.Errorf("policy preview unavailable: %w", err)
	}
	fmt.Printf("%d new retirements proposed\n", len(changes))
	for _, change := range changes {
		fmt.Println(change)
	}
	return nil
}

func serverCommand(ctx context.Context, cmd string, fs *flag.FlagSet, args []string) error {
	conf := fs.String("config", "", "native server JSON (offline for administrative commands)")
	var client, monitor, socket string
	if cmd == "inspect" || cmd == "decommission" || cmd == "ack-retired" {
		fs.StringVar(&client, "client", "", "client namespace")
	}
	if cmd == "ack-retired" {
		fs.StringVar(&monitor, "monitor", "", "local ID confirmed paused or deleted in Kuma")
	}
	if cmd == "decommission" || cmd == "ack-retired" {
		fs.StringVar(&socket, "socket", "", "local admin socket")
	}
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	if cmd != "serve" && cmd != "init" && client == "" {
		return usageError("missing -client")
	}
	if cmd == "ack-retired" && monitor == "" {
		return usageError("missing -monitor")
	}
	if *conf == "" {
		if cmd == "ack-retired" || cmd == "decommission" {
			return localRequest(ctx, cmd, socket, client, monitor, false, os.Stdout)
		}
		return usageError("missing -config")
	}
	if socket != "" {
		return usageError("choose -socket or -config")
	}
	c, err := magic.Load(*conf)
	if err != nil {
		return err
	}
	switch cmd {
	case "init":
		return magic.Initialize(c)
	case "inspect":
		status, err := magic.Inspect(c, client, time.Now().UTC())
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(status)
	case "serve":
		return serve(ctx, c)
	default:
		return magic.OfflineAdmin(c, cmd, client, monitor)
	}
}

func serve(ctx context.Context, c magic.Config) error {
	// Bind before revalidation so a busy listener cannot commit policy changes.
	public, err := net.Listen("tcp", c.Listen)
	if err != nil {
		return err
	}
	defer public.Close()
	s, err := magic.Open(c)
	if err != nil {
		return err
	}
	defer s.Close()
	private, err := s.ListenAdmin()
	if err != nil {
		return err
	}
	defer private.Close()
	api := magic.API{Config: c, Store: s}
	receiver := httpServer(api.Handler())
	admin := httpServer(s.AdminHandler())
	done := make(chan error, 2)
	go func() { done <- receiver.Serve(public) }()
	go func() { done <- admin.Serve(private) }()
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
		case err = <-done:
		case <-ticker.C:
			api.Retry()
			continue
		}
		shutdown, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		return errors.Join(err, receiver.Shutdown(shutdown), admin.Shutdown(shutdown))
	}
}

func httpServer(handler http.Handler) *http.Server {
	return &http.Server{
		Handler: handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second,
		WriteTimeout: 30 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 16 << 10,
	}
}

func newFile(path, value string) error {
	f, e := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return e
	}
	_, e = fmt.Fprintln(f, value)
	if e == nil {
		e = f.Sync()
	}
	ce := f.Close()
	if e == nil {
		e = ce
	}
	if e != nil {
		return errors.Join(e, os.Remove(path))
	}
	return e
}

func generate(token, hash string) error {
	t, h, e := magic.NewToken()
	if e != nil {
		return e
	}
	if e = newFile(token, t); e != nil {
		return e
	}
	if e = newFile(hash, h); e != nil {
		return errors.Join(e, os.Remove(token))
	}
	return e
}
