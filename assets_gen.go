//go:build ignore

// This program updates the third-party files in _assets to the latest
// versions published on the npm registry. Run it with:
//
//	go generate
package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha512"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
)

type asset struct {
	src string // path inside the package tarball
	dst string // path under _assets
}

type pkg struct {
	name   string
	assets []asset
	// header returns text prepended to every file, or "" for none.
	header func(version, license string) string
}

var pkgs = []pkg{
	{
		name: "livereload-js",
		assets: []asset{
			{"package/dist/livereload.js", "livereload.js"},
		},
	},
	{
		name: "@highlightjs/cdn-assets",
		assets: []asset{
			{"package/highlight.min.js", "highlight.min.js"},
			{"package/styles/github.css", "github.css"},
			{"package/styles/github-dark.css", "github-dark.css"},
		},
	},
	{
		name: "github-markdown-css",
		assets: []asset{
			{"package/github-markdown.css", "github-markdown.css"},
			{"package/github-markdown-light.css", "github-markdown-light.css"},
			{"package/github-markdown-dark.css", "github-markdown-dark.css"},
		},
		header: func(version, license string) string {
			return fmt.Sprintf("/*! github-markdown-css v%s | %s License | https://github.com/sindresorhus/github-markdown-css */\n", version, license)
		},
	},
}

type packument struct {
	Version string `json:"version"`
	License string `json:"license"`
	Dist    struct {
		Tarball   string `json:"tarball"`
		Integrity string `json:"integrity"`
	} `json:"dist"`
}

func get(u string) ([]byte, error) {
	resp, err := http.Get(u)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s: %s", u, resp.Status)
	}
	return io.ReadAll(resp.Body)
}

func update(p pkg) error {
	b, err := get("https://registry.npmjs.org/" + p.name + "/latest")
	if err != nil {
		return err
	}
	var meta packument
	if err := json.Unmarshal(b, &meta); err != nil {
		return fmt.Errorf("%s: %w", p.name, err)
	}

	tgz, err := get(meta.Dist.Tarball)
	if err != nil {
		return err
	}
	sum := sha512.Sum512(tgz)
	if want, got := meta.Dist.Integrity, "sha512-"+base64.StdEncoding.EncodeToString(sum[:]); want != got {
		return fmt.Errorf("%s: integrity mismatch: want %s, got %s", p.name, want, got)
	}

	files := map[string][]byte{}
	for _, a := range p.assets {
		files[a.src] = nil
	}
	gz, err := gzip.NewReader(bytes.NewReader(tgz))
	if err != nil {
		return fmt.Errorf("%s: %w", p.name, err)
	}
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return fmt.Errorf("%s: %w", p.name, err)
		}
		if _, ok := files[hdr.Name]; !ok {
			continue
		}
		if files[hdr.Name], err = io.ReadAll(tr); err != nil {
			return fmt.Errorf("%s: %w", p.name, err)
		}
	}

	for _, a := range p.assets {
		data := files[a.src]
		if data == nil {
			return fmt.Errorf("%s@%s: %s not found", p.name, meta.Version, a.src)
		}
		if p.header != nil {
			data = append([]byte(p.header(meta.Version, meta.License)), data...)
		}
		if err := os.WriteFile(filepath.Join("_assets", a.dst), data, 0o644); err != nil {
			return err
		}
		fmt.Printf("%s@%s: _assets/%s\n", p.name, meta.Version, a.dst)
	}
	return nil
}

func main() {
	for _, p := range pkgs {
		if err := update(p); err != nil {
			log.Fatal(err)
		}
	}
}
