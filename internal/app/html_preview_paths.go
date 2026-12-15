package app

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"net/url"
	"path"
	"regexp"
	"strings"

	"golang.org/x/net/html"
)

// Preserve native relative resolution (including fetch and module imports).
// Rewrite file: URLs, site-root paths and explicitly referenced siblings only
// in the served copy. Never pass browser-supplied absolute paths to the worker.
func (p *htmlPreview) rewrite(name string, data []byte, entry bool) []byte {
	refs := make(map[string]string)
	dir := path.Dir(p.key.entry)
	link := func(raw string) string {
		u, err := url.Parse(strings.TrimSpace(raw))
		if err != nil || u.Path == "" || u.User != nil || (u.Scheme != "" && u.Scheme != "file") ||
			(u.Host != "" && !(u.Scheme == "file" && u.Host == "localhost")) || strings.HasPrefix(raw, "//") {
			return raw
		}
		target := u.Path
		switch {
		case !path.IsAbs(target):
			target = path.Join(path.Dir(name), target)
		case u.Scheme == "" && !strings.HasPrefix(target, dir+"/"):
			// Common site-root paths are relative to the report. Other
			// absolute device paths must pass the worker's media-only check.
			first, _, nested := strings.Cut(strings.TrimPrefix(target, "/"), "/")
			if !nested || first == "assets" || first == "images" || first == "css" || first == "js" || first == "fonts" || first == "media" || first == "videos" || first == "data" {
				target = path.Join(dir, target)
			}
		}
		target = path.Clean(target)
		rel, inside := strings.CutPrefix(target, dir+"/")
		if !inside {
			rel = fmt.Sprintf("_media/%x/%s", sha256.Sum256([]byte(target)), path.Base(target))
		}
		if len(refs) >= 4096 {
			return raw
		}
		refs[rel] = target
		if inside && !path.IsAbs(u.Path) && u.Scheme == "" {
			return raw
		}
		u.Scheme, u.Host, u.RawPath, u.Path = "", "", "", p.prefix+rel
		return u.String()
	}
	css := func(text string) string {
		return previewCSSURL.ReplaceAllStringFunc(text, func(match string) string {
			groups := previewCSSURL.FindStringSubmatch(match)
			return groups[1] + link(groups[2]) + groups[3]
		})
	}
	if entry {
		data = rewritePreviewHTML(data, link, css)
	} else {
		data = []byte(css(string(data)))
	}
	p.mu.Lock()
	if entry {
		p.refs = refs
		p.mediaVersions = nil
	} else {
		if p.refs == nil {
			p.refs = make(map[string]string)
		}
		for rel, target := range refs {
			if len(p.refs) >= 4096 {
				break
			}
			p.refs[rel] = target
		}
	}
	p.mu.Unlock()
	return data
}

var previewCSSURL = regexp.MustCompile(`(?i)(url\(\s*["']?|@import\s+["'])([^)"']+?)(["']?\s*\)|["'])`)

func rewritePreviewHTML(data []byte, link, css func(string) string) []byte {
	var out bytes.Buffer
	z := html.NewTokenizer(bytes.NewReader(data))
	style := false
	for {
		typ := z.Next()
		raw := z.Raw()
		switch typ {
		case html.ErrorToken:
			return out.Bytes()
		case html.StartTagToken, html.SelfClosingTagToken:
			// Token() may unescape in place. Keep untouched tags verbatim.
			pos := out.Len()
			out.Write(raw)
			tok := z.Token()
			style = tok.Data == "style"
			changed := false
			for i, a := range tok.Attr {
				value := a.Val
				switch a.Key {
				case "src", "poster", "href", "xlink:href":
					value = link(value)
				case "style":
					value = css(value)
				case "srcset":
					if !strings.Contains(value, "data:") {
						parts := strings.Split(value, ",")
						for j, item := range parts {
							fields := strings.Fields(item)
							if len(fields) > 0 {
								fields[0] = link(fields[0])
								parts[j] = strings.Join(fields, " ")
							}
						}
						value = strings.Join(parts, ", ")
					}
				}
				if value != a.Val {
					tok.Attr[i].Val = value
					changed = true
				}
			}
			if changed {
				out.Truncate(pos)
				out.WriteString(tok.String())
			}
			continue
		case html.EndTagToken:
			style = false
		case html.TextToken:
			if style {
				out.WriteString(css(string(raw)))
				continue
			}
		}
		out.Write(raw)
	}
}
