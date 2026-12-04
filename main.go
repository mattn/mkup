package main

import (
	"embed"
	"errors"
	"flag"
	"fmt"
	"log"
	"mime"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"

	"github.com/fswatcher/fswatcher"

	"github.com/omeid/livereload"
	"github.com/russross/blackfriday/v2"
)

const name = "mkup"

const version = "0.0.10"

var revision = "HEAD"

const (
	template = `
<!DOCTYPE html>
<html>
<head>
<meta charset="UTF-8">
<title>%s</title>
<link rel="stylesheet" href="/_assets/sanitize.css" media="all">
<link rel="stylesheet" href="/_assets/style.css" media="all">
<link rel="stylesheet" href="/_assets/github-dark.css" media="all">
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
)

func useLiveReloadPort(lrs *livereload.Server) string {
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
		log.Fatal(http.ListenAndServe(":35729", mux))
	}()
	return "(location.hostname || 'localhost') + ':35729/livereload.js?snipver=1'"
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
		w.Write(fmt.Appendf(nil, template, name, lrjsPath, string(b)))
	})

	server := &http.Server{
		Addr: *addr,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			log.Printf("%s %s %s", r.RemoteAddr, r.Method, r.URL.RequestURI())
			http.DefaultServeMux.ServeHTTP(w, r)
		}),
	}

	fmt.Fprintln(os.Stderr, "Listening at "+*addr)
	log.Fatal(server.ListenAndServe())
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
