//go:build unix

package main

import (
	"crypto/rand"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"

	micro "github.com/qubeekio/micro/core"
	"github.com/qubeekio/micro/pkg/version"
)

const envFile = ".micro.env"

//go:embed compose.yaml
var starterCompose string

func composeFor(build string) string {
	image := "micro:local"
	if ok, _ := regexp.MatchString(`^v1\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`, build); ok {
		image = "ghcr.io/qubeekio/micro:" + strings.TrimPrefix(build, "v")
	}
	return strings.Replace(starterCompose, "ghcr.io/qubeekio/micro:1.0.0", image, 1)
}

// Keep the binary independent of checkout files, including in the release image.
const articles = `name: articles
description: Articles
fields:
  title: {type: string, required: true, max: 255}
  slug: {type: string, required: true, unique: true}
  notes: {type: markdown, private: true}
  sections:
    type: repeater
    fields:
      heading: {type: string, required: true}
      text: {type: markdown}
search: [title]
filters: [slug]
sort: [title]
defaultSort: title
`

func trusted(info os.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && int(stat.Uid) == os.Geteuid() && info.Mode().Perm()&0022 == 0
}

func checkDir(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() || !trusted(info) {
		return fmt.Errorf("%s must be a directory owned by the current user without group or other write access", path)
	}
	return nil
}

func initProject() error {
	if err := checkDir("."); err != nil {
		return err
	}
	// Detect conflicts before creating anything. Mkdir and O_EXCL also enforce
	// exclusivity if another init races us after this preflight.
	for _, path := range []string{envFile, "collections", "data", "compose.yaml"} {
		if _, err := os.Lstat(path); err == nil {
			return fmt.Errorf("init: %s already exists", path)
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	if err := os.Mkdir("collections", 0755); err != nil {
		return err
	}
	dir, err := os.OpenFile("collections", os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_DIRECTORY, 0)
	if err != nil {
		return err
	}
	defer dir.Close()
	// A bind-mounted schema must be readable by the image user even with umask 077.
	if err := dir.Chmod(0755); err != nil {
		return err
	}
	if err := os.Mkdir("data", 0700); err != nil {
		return err
	}
	// Pin the verified directory before creating the nested file.
	root, err := os.OpenRoot("collections")
	if err != nil {
		return err
	}
	defer root.Close()
	original, err := dir.Stat()
	if err != nil {
		return err
	}
	if current, err := root.Stat("."); err != nil || !os.SameFile(original, current) {
		return errors.New("collections changed during init")
	}
	if err := createFile(root.OpenFile, "articles.yaml", articles, 0644); err != nil {
		return err
	}
	if err := createFile(os.OpenFile, "compose.yaml", composeFor(version.Version), 0644); err != nil {
		return err
	}
	var admin, editor [32]byte
	rand.Read(admin[:])
	rand.Read(editor[:])
	return createFile(os.OpenFile, envFile, fmt.Sprintf("APP_TOKEN=%x\nAPP_EDITOR_TOKEN=%x\n", admin, editor), 0600)
}

func createFile(open func(string, int, os.FileMode) (*os.File, error), path, content string, mode os.FileMode) error {
	f, err := open(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	if err = f.Chmod(mode); err == nil {
		_, err = f.WriteString(content)
	}
	return errors.Join(err, f.Close())
}

// Only the executable opts in. Embedded users, management clients and explicit
// schema deployments (including /config in Docker) never consult local tokens.
func projectConfig(command string) (*micro.Config, error) {
	cfg, err := micro.Load()
	if err != nil || os.Getenv("APP_SCHEMA_DIR") != "" {
		return cfg, err
	}
	info, err := os.Lstat(envFile)
	if errors.Is(err, os.ErrNotExist) {
		return cfg, nil
	}
	if err != nil {
		return nil, err
	}
	if err := checkDir("."); err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || !trusted(info) || info.Mode().Perm() != 0600 || info.Sys().(*syscall.Stat_t).Nlink != 1 {
		return nil, errors.New(".micro.env must be a private regular file owned by the current user (0600, no links)")
	}
	if err := checkDir("collections"); err != nil {
		return nil, err
	}
	entries, err := os.ReadDir("collections")
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		if filepath.Ext(entry.Name()) == ".yaml" {
			file, err := entry.Info()
			if err != nil || !file.Mode().IsRegular() || !trusted(file) {
				return nil, errors.New("collections: expected trusted regular YAML files")
			}
		}
	}
	cfg.SchemaDir = "collections"
	if command == "validate" {
		return cfg, nil
	}
	if cfg.DataDir == "data" {
		if err := checkDir("data"); err != nil {
			return nil, err
		}
	}
	_, adminSet := os.LookupEnv("APP_TOKEN")
	_, editorSet := os.LookupEnv("APP_EDITOR_TOKEN")
	if adminSet && editorSet {
		return cfg, nil
	}
	tokens, err := readTokens(info)
	if err != nil {
		return nil, err
	}
	if !adminSet {
		cfg.Token = tokens[1]
	}
	if !editorSet {
		cfg.EditorToken = tokens[2]
	}
	return cfg, cfg.CheckPreview()
}

var tokenPair = regexp.MustCompile(`^APP_TOKEN=([a-f0-9]{64})\nAPP_EDITOR_TOKEN=([a-f0-9]{64})\n$`)

func readTokens(expected os.FileInfo) ([]string, error) {
	f, err := os.OpenFile(envFile, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !os.SameFile(info, expected) {
		return nil, errors.New(".micro.env changed while opening")
	}
	data, err := io.ReadAll(io.LimitReader(f, 256))
	if err != nil {
		return nil, err
	}
	match := tokenPair.FindStringSubmatch(string(data))
	if match == nil || match[1] == match[2] {
		return nil, errors.New("invalid .micro.env: expected distinct APP_TOKEN and APP_EDITOR_TOKEN as generated by micro init")
	}
	return match, nil
}
