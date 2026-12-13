package main

import (
	"embed"
	"errors"
	"flag"
	"fmt"
	"log"
	"mime"
	"net"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"

	"github.com/fswatcher/fswatcher"

	"github.com/omeid/livereload"
	"github.com/russross/blackfriday/v2"
)

const name = "mkup"

const version = "0.0.12"

var revision = "HEAD"

const (
	template = `
<!DOCTYPE html>
<html data-theme="%s">
<head>
<meta charset="UTF-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>%s</title>
%s<link rel="stylesheet" href="/_assets/style.css" media="all">
<script src="/_assets/highlight.min.js"></script>
<script>hljs.highlightAll();</script>
<script>document.write('<script src="'
	+ location.protocol + '//'
	+ %s + '"\>\</script\>')</script>
</head>
<body>
<div class="markdown-body">%s</div>
</body>
</html>
`
	extensions = blackfriday.NoIntraEmphasis |
		blackfriday.Tables |
		blackfriday.FencedCode |
		blackfriday.Autolink |
		blackfriday.Strikethrough |
		blackfriday.SpaceHeadings |
		blackfriday.Footnotes
)

var (
	addr        = flag.String("http", ":8000", "HTTP service address (e.g., ':8000')")
	usehttpport = flag.Bool("usehttpport", false, "serve LiveReload on the same port as HTTP")
	theme       = flag.String("theme", "auto", "color theme: auto, light or dark")
)

// stylesheets returns the <link> elements for the given theme.
func stylesheets(theme string) (string, error) {
	switch theme {
	case "auto":
		return `<link rel="stylesheet" href="/_assets/github-markdown.css" media="all">
<link rel="stylesheet" href="/_assets/github.css" media="(prefers-color-scheme: light)">
<link rel="stylesheet" href="/_assets/github-dark.css" media="(prefers-color-scheme: dark)">
`, nil
	case "light":
		return `<link rel="stylesheet" href="/_assets/github-markdown-light.css" media="all">
<link rel="stylesheet" href="/_assets/github.css" media="all">
`, nil
	case "dark":
		return `<link rel="stylesheet" href="/_assets/github-markdown-dark.css" media="all">
<link rel="stylesheet" href="/_assets/github-dark.css" media="all">
`, nil
	}
	return "", fmt.Errorf("unknown theme %q: must be auto, light or dark", theme)
}

// maxPortTries is how many consecutive ports are tried when the default
// port is already in use.
const maxPortTries = 100

// listen listens on addr. If fallback is true and the port is already in
// use, the following ports are tried in order.
func listen(addr string, fallback bool) (net.Listener, error) {
	ln, err := net.Listen("tcp", addr)
	if err == nil || !fallback || !errors.Is(err, syscall.EADDRINUSE) {
		return ln, err
	}
	host, portStr, serr := net.SplitHostPort(addr)
	if serr != nil {
		return nil, err
	}
	port, serr := strconv.Atoi(portStr)
	if serr != nil {
		return nil, err
	}
	for i := 1; i < maxPortTries && port+i <= 65535; i++ {
		next := net.JoinHostPort(host, strconv.Itoa(port+i))
		ln, nerr := net.Listen("tcp", next)
		if nerr == nil {
			return ln, nil
		}
		if !errors.Is(nerr, syscall.EADDRINUSE) {
			return nil, nerr
		}
	}
	return nil, err
}

func useLiveReloadPort(lrs *livereload.Server) string {
	ln, err := listen(":35729", true)
	if err != nil {
		log.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	go func() {
		mux := http.NewServeMux()
		mux.HandleFunc("/livereload.js", func(w http.ResponseWriter, r *http.Request) {
			b, err := local.ReadFile("_assets/livereload.js")
			if err != nil {
				http.Error(w, "404 page not found", 404)
				return
			}
			w.Header().Set("Content-Type", "application/javascript")
			w.Write(b)
		})
		mux.Handle("/", lrs)
		log.Fatal(http.Serve(ln, mux))
	}()
	return fmt.Sprintf("(location.hostname || 'localhost') + ':%d/livereload.js?snipver=1'", port)
}

//go:embed _assets
var local embed.FS

func useHttpPort(lrs *livereload.Server) string {
	http.Handle("/livereload", lrs)
	return "location.host + '/_assets/livereload.js?snipver=1'"
}

func main() {
	runtime.GOMAXPROCS(runtime.NumCPU())
	flag.Parse()
	links, err := stylesheets(*theme)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	cwd, _ := os.Getwd()
	root, err := os.OpenRoot(cwd)
	if err != nil {
		log.Fatal(err)
	}
	defer root.Close()

	lrs := livereload.New("mkup")
	defer lrs.Close()
	var lrjsPath string
	if *usehttpport {
		lrjsPath = useHttpPort(lrs)
	} else {
		lrjsPath = useLiveReloadPort(lrs)
	}

	fsw, err := fswatcher.NewWatcher()
	if err != nil {
		log.Printf("cannot watch files, live reload disabled: %v", err)
		if errors.Is(err, syscall.EMFILE) && runtime.GOOS == "linux" {
			log.Println("hint: increase the inotify limit, e.g. sudo sysctl fs.inotify.max_user_instances=512")
		}
	} else {
		go watch(fsw, cwd, lrs)
	}

	fs := http.FileServer(http.Dir(cwd))
	http.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		name := r.URL.Path
		if strings.HasPrefix(name, "/_assets/") {
			b, err := local.ReadFile(name[1:])
			if err != nil {
				http.Error(w, "404 page not found", 404)
				return
			}

			w.Header().Set("Content-Type", mime.TypeByExtension(filepath.Ext(name)))
			w.Write(b)
			return
		}
		ext := filepath.Ext(name)
		if ext != ".md" && ext != ".mkd" && ext != ".markdown" {
			fs.ServeHTTP(w, r)
			return
		}
		b, err := root.ReadFile(path.Clean("/" + name)[1:])
		if err != nil {
			if os.IsNotExist(err) {
				http.Error(w, "404 page not found", 404)
				return
			}
			http.Error(w, err.Error(), 500)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		renderer := blackfriday.NewHTMLRenderer(blackfriday.HTMLRendererParameters{})
		b = blackfriday.Run(
			b,
			blackfriday.WithRenderer(renderer),
			blackfriday.WithExtensions(extensions),
		)
		w.Write(fmt.Appendf(nil, template, *theme, name, links, lrjsPath, string(b)))
	})

	server := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			log.Printf("%s %s %s", r.RemoteAddr, r.Method, r.URL.RequestURI())
			http.DefaultServeMux.ServeHTTP(w, r)
		}),
	}

	// Fall back to the next free port only when -http was not given.
	explicit := false
	flag.Visit(func(f *flag.Flag) {
		if f.Name == "http" {
			explicit = true
		}
	})
	ln, err := listen(*addr, !explicit)
	if err != nil {
		log.Fatal(err)
	}
	host, _, _ := net.SplitHostPort(*addr)
	fmt.Fprintln(os.Stderr, "Listening at "+net.JoinHostPort(host, strconv.Itoa(ln.Addr().(*net.TCPAddr).Port)))
	log.Fatal(server.Serve(ln))
}

func watch(fsw *fswatcher.Watcher, cwd string, lrs *livereload.Server) {
	fsw.Add(cwd, fswatcher.All)
	filepath.Walk(cwd, func(path string, info os.FileInfo, err error) error {
		if info == nil {
			return err
		}
		if !info.IsDir() {
			return nil
		}
		fsw.Add(path, fswatcher.All)
		return nil
	})

	for {
		select {
		case event := <-fsw.Events:
			if path, err := filepath.Rel(cwd, event.Name); err == nil {
				path = "/" + filepath.ToSlash(path)
				log.Println("reload", path)
				lrs.Reload(path, true)
			}
		case err := <-fsw.Errors:
			if err != nil {
				log.Println(err)
			}
		}
	}
}
