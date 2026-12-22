// Package plugins hosts explicitly trusted device-local extensions.
package plugins

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"shioji/internal/domain"
)

var identifier = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,95}$`)
var badManifest = errors.New("插件清单无效或需要其他宿主版本")

func Inspect(path string) (domain.Plugin, error) { p, _, err := snapshot(path); return p, err }

func snapshot(path string) (domain.Plugin, map[string][]byte, error) {
	var p domain.Plugin
	if !filepath.IsAbs(path) {
		return p, nil, errors.New("请选择设备上的绝对路径")
	}
	path = filepath.Clean(path)
	root, err := os.OpenRoot(path)
	if err != nil {
		return p, nil, err
	}
	defer root.Close()
	files := map[string][]byte{}
	sum := sha256.New()
	left := int64(32 << 20)
	count := 0
	err = fs.WalkDir(root.FS(), ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		count++
		if count > 4096 || len(name) > 1024 {
			return errors.New("插件包文件过多或路径过长")
		}
		if d.IsDir() {
			if d.Name() == ".git" {
				return fs.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return errors.New("插件包不支持链接或特殊文件")
		}
		f, err := root.Open(name)
		if err != nil {
			return err
		}
		defer f.Close()
		b, err := io.ReadAll(io.LimitReader(f, left+1))
		if err != nil {
			return err
		}
		left -= int64(len(b))
		if left < 0 {
			return errors.New("插件包超过 32 MiB")
		}
		files[name] = b
		fmt.Fprintf(sum, "%d:%s:%d:", len(name), name, len(b))
		sum.Write(b)
		return nil
	})
	if err != nil {
		return p, nil, err
	}
	if b, ok := files["plugin.json"]; ok {
		dec := json.NewDecoder(bytes.NewReader(b))
		dec.DisallowUnknownFields()
		if dec.Decode(&p.PluginManifest) != nil || dec.Decode(new(any)) != io.EOF {
			return p, nil, badManifest
		}
	} else {
		var pkg struct {
			Name, Version, Main string
			Keywords            []string
		}
		if json.Unmarshal(files["package.json"], &pkg) != nil || !slices.Contains(pkg.Keywords, "opencode-plugin") {
			return p, nil, errors.New("未找到 plugin.json 或兼容的 OpenCode 供应商包")
		}
		p.Provider = true
		p.API = 1
		p.Name = pkg.Name
		p.Version = pkg.Version
		p.ID = strings.ReplaceAll(strings.TrimPrefix(pkg.Name, "@"), "/", ".")
		p.Entry = strings.TrimPrefix(pkg.Main, "./")
	}
	p.Source = path
	p.Digest = fmt.Sprintf("%x", sum.Sum(nil))
	if _, ok := files[p.Entry]; !ok || !fs.ValidPath(p.Entry) || !slices.Contains([]string{".js", ".mjs", ".cjs"}, filepath.Ext(p.Entry)) {
		return p, nil, badManifest
	}
	if p.API != 1 || !valid(domain.PluginAction{ID: p.ID, Name: p.Name}) || len(p.Version) == 0 || len(p.Version) > 80 || (!p.Provider && len(p.Commands)+len(p.Tools)+len(p.Events) == 0) {
		return p, nil, badManifest
	}
	for _, group := range [][]domain.PluginAction{p.Commands, p.Tools} {
		seen := map[string]bool{}
		for _, a := range group {
			if !valid(a) || seen[a.ID] {
				return p, nil, badManifest
			}
			seen[a.ID] = true
		}
	}
	for i, e := range p.Events {
		if (e != "turn.completed" && e != "turn.failed") || slices.Contains(p.Events[:i], e) {
			return p, nil, badManifest
		}
	}
	keys := map[string]bool{}
	for _, f := range p.Settings {
		if !valid(f.PluginAction) || keys[f.ID] || (f.Type != "text" && f.Type != "bool") {
			return p, nil, badManifest
		}
		keys[f.ID] = true
	}
	return p, files, nil
}
func valid(a domain.PluginAction) bool {
	return identifier.MatchString(a.ID) && strings.TrimSpace(a.Name) != "" && len(a.Name) <= 160 && !strings.ContainsAny(a.Name, "\n\r\x00")
}

func checkConfig(p domain.Plugin, c domain.PluginConfig) error {
	invalid := errors.New("配置与插件声明不匹配")
	for _, e := range c.Events {
		if !slices.Contains(p.Events, e) {
			return invalid
		}
	}
	if len(c.Profiles) > 0 && len(p.Tools) == 0 {
		return invalid
	}
	for k, v := range c.Settings {
		i := slices.IndexFunc(p.Settings, func(f domain.PluginField) bool { return f.ID == k })
		if i < 0 || len(v) > 4096 || (p.Settings[i].Type == "bool" && v != "true" && v != "false") {
			return invalid
		}
	}
	return nil
}
