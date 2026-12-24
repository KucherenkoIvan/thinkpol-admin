package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/KucherenkoIvan/go-kernel/app"
	"github.com/KucherenkoIvan/go-kernel/events"
	"github.com/KucherenkoIvan/go-kernel/httpapi"
	"github.com/gin-gonic/gin"

	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/shared/infra/storage"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/shared/infra/web"
)

type config struct {
	dir    string
	noOpen bool
	devUI  string
}

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

func runServe(fs *flag.FlagSet, args []string, stdout, stderr io.Writer) error {
	var cfg config
	fs.StringVar(&cfg.dir, "dir", ".", "folder of the database")
	fs.BoolVar(&cfg.noOpen, "no-open", false, "only print the link, don't open the browser")
	fs.StringVar(&cfg.devUI, "dev-ui", "", "development: take the page from the Vite server at this URL")
	if err := parseArgs(fs, args, 0); err != nil {
		return err
	}
	slog.SetDefault(slog.New(slog.NewTextHandler(stderr, &slog.HandlerOptions{Level: slog.LevelWarn})))
	return serve(context.Background(), cfg, stdout)
}

// serve runs the app until ctx ends or a signal comes, and writes the link to out.
func serve(ctx context.Context, cfg config, out io.Writer) error {
	page, err := web.Page(cfg.devUI)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(cfg.dir, 0o700); err != nil {
		return err
	}
	db, err := storage.Open(ctx, filepath.Join(cfg.dir, "tpol-admin.db"))
	if err != nil {
		return err
	}
	// Always a new port: a program that had a fixed one before could have left
	// a service worker in the browser and own the page.
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		_ = db.Close()
		return err
	}

	pub := events.NewChannelPublisher()
	networkFeature := network.New(db, pub)
	session := web.NewSession(lis.Addr())
	r := newRouter(lis.Addr(), session, cfg.devUI, page, networkFeature)

	_, _ = fmt.Fprintln(out, session.Link())
	if !cfg.noOpen && runtime.GOOS == "darwin" {
		go openBrowser(session.Link())
	}

	return app.Run(ctx,
		app.Adapter{Name: "sqlite", Close: func(context.Context) error { return db.Close() }},
		app.Adapter{Name: "events", Run: pub.Run, Close: pub.Close},
		app.Adapter{Name: "changes", Run: networkFeature.RunChanges},
		app.Adapter{Name: "machines", Run: networkFeature.RunMachines},
		app.Adapter{Name: "http", Run: func(ctx context.Context) error { return httpapi.Serve(ctx, r, lis) }},
	)
}

func newRouter(addr net.Addr, session *web.Session, devUI string, page http.Handler, networkFeature *network.Feature) *gin.Engine {
	r := httpapi.NewRouter(
		httpapi.WithAllowedHosts(addr.String()),
		httpapi.WithErrorStatus("not_found", http.StatusNotFound),
	)
	r.RedirectTrailingSlash = false // gin redirects before any middleware runs
	r.Use(web.Headers(devUI), session.SameOrigin)
	r.GET("/open", session.Open)
	r.Use(session.RequireCookie) // every route below, unknown ones included
	networkFeature.RegisterRoutes(r.Group("/api", session.RequireKey))
	r.NoRoute(gin.WrapH(page))
	return r
}

// openBrowser passes the link through stdin: any program can read another's
// arguments, and the first to use the link gets the session.
func openBrowser(link string) {
	osascript := exec.Command("osascript", "-")
	osascript.Stdin = strings.NewReader(`open location "` + link + `"`)
	if err := osascript.Run(); err != nil {
		slog.Warn("could not open the browser, use the link", "error", err)
	}
}
