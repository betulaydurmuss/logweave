package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/betulaydurmuss/logweave/internal/demo"
	"github.com/betulaydurmuss/logweave/internal/logging"
	"github.com/betulaydurmuss/logweave/internal/server"
	"github.com/betulaydurmuss/logweave/internal/store"
)

func init() {
	register(command{"serve", "follow files and search them in the browser", serveCmd})
}

func serveCmd(args []string, stdout, stderr io.Writer) error {
	fs := newFlags("serve", stderr, "file...")
	addr := fs.String("addr", "127.0.0.1:8752", "panel listen address")
	listenAny := fs.Bool("listen-any", false, "permit a panel address other than loopback")
	token := fs.String("token", os.Getenv("LOGWEAVE_TOKEN"), "API token (default $LOGWEAVE_TOKEN)")
	tail := fs.Int64("tail", 0, "start each file this many bytes from its end (0 reads it all)")
	maxRecs := fs.Int("max", store.DefaultMax, "records kept in memory; the oldest go first")
	every := fs.Duration("every", 500*time.Millisecond, "how often files are checked for new lines")
	demoMode := fs.Bool("demo", false, "follow five invented logs from a small shop, with an incident in them")
	logFormat := fs.String("log-format", "text", "log format: text or json")
	logLevel := fs.String("log-level", "info", "log level")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *demoMode == (fs.NArg() > 0) {
		fs.Usage()
		return errUsage
	}
	if err := checkListen(*addr, *listenAny); err != nil {
		return err
	}
	if *listenAny && *token == "" {
		return errors.New("-listen-any needs -token (or $LOGWEAVE_TOKEN): the panel shows every line of every file")
	}
	log, err := logging.New(stderr, *logFormat, *logLevel)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	st := store.New(*maxRecs)
	mode := "live"
	var files []string
	if *demoMode {
		dir, err := os.MkdirTemp("", "logweave-demo-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(dir)
		shop, err := demo.New(dir, time.Now(), uint64(time.Now().UnixNano())) //nolint:gosec // a seed
		if err != nil {
			return err
		}
		defer shop.Close()
		shop.History(time.Now())
		go shop.Live(ctx)
		for _, f := range demo.Files {
			files = append(files, filepath.Join(dir, f))
		}
		mode = "demo"
	} else {
		if files, err = expandFollow(fs.Args()); err != nil {
			return err
		}
	}
	names := sourceNames(files)
	for _, f := range files {
		go func(f string) {
			_ = st.Follow(ctx, names[f], f, store.FollowOptions{Tail: *tail, Every: *every})
		}(f)
	}

	srv := &http.Server{
		Handler:           server.New(server.Options{Store: st, Log: log, Token: *token, Meta: server.Meta{Version: version, Started: time.Now().UTC(), Mode: mode}}),
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}
	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		return err
	}
	link := panelURL(ln.Addr().String(), *token)
	log.Info("panel", "url", link, "files", len(files), "mode", mode)
	fmt.Fprintf(stdout, "panel: %s\n", link)
	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()
	select {
	case err = <-errc:
		return err
	case <-ctx.Done():
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return srv.Shutdown(shutdown)
}

// expandFollow is expand for files to follow: stdin cannot be followed,
// and a name with no match is kept, in case the file appears later.
func expandFollow(args []string) ([]string, error) {
	var out []string
	for _, a := range args {
		if a == "-" {
			return nil, errors.New("serve follows files; pipe into `logweave cat -` instead")
		}
		if strings.ContainsAny(a, "*?[") {
			m, err := filepath.Glob(a)
			if err != nil {
				return nil, err
			}
			out = append(out, m...)
			continue
		}
		out = append(out, a)
	}
	if len(out) == 0 {
		return nil, errors.New("no files to follow")
	}
	return out, nil
}

// checkListen refuses an address outside loopback unless allowed.
func checkListen(addr string, any bool) error {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("listen address %q: %w", addr, err)
	}
	if any || strings.EqualFold(host, "localhost") {
		return nil
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		return nil
	}
	return fmt.Errorf("refusing to listen on %q: use a loopback address or pass -listen-any", addr)
}

func panelURL(addr, token string) string {
	u := url.URL{Scheme: "http", Host: addr, Path: "/"}
	if token != "" {
		u.RawQuery = url.Values{"token": {token}}.Encode()
	}
	return u.String()
}
