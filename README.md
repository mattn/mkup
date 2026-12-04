# mkup

Portable Markdown Previewer

## Usage

```shell
$ mkup
```

Then open `http://localhost:8000/README.md` in your browser.

| Flag | Default | Description |
|------|---------|-------------|
| `-http` | `:8000` | HTTP service address |
| `-usehttpport` | `false` | Serve LiveReload on the same port as HTTP |
| `-theme` | `auto` | Color theme: `auto` (follow the OS setting), `light` or `dark` |

The stylesheet is based on [github-markdown-css](https://github.com/sindresorhus/github-markdown-css).

## Installation

```shell
$ go get github.com/mattn/mkup
```

## License

http://mattn.mit-license.org/2021

## Author

Yasuhiro Matsumoto (a.k.a mattn)
