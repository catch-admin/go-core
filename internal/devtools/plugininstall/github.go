package plugininstall

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json/v2"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/Masterminds/semver/v3"
)

type githubRelease struct {
	Repository string `json:"repository"`
	Tag        string `json:"tag"`
	Commit     string `json:"commit"`
	Digest     string `json:"sha256"`
}

var (
	repoName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9-]*/[a-zA-Z0-9_.-]+$`)
	commitID = regexp.MustCompile(`^[0-9a-f]{40}$`)
)

func parsePluginSource(source string) (githubRelease, error) {
	repo, tag, specified := strings.Cut(source, "@")
	if !repoName.MatchString(repo) || strings.HasSuffix(repo, "/.") || strings.HasSuffix(repo, "/..") {
		return githubRelease{}, fmt.Errorf("expected a public GitHub owner/repository")
	}
	if specified {
		if _, err := semver.StrictNewVersion(strings.TrimPrefix(tag, "v")); err != nil {
			return githubRelease{}, fmt.Errorf("expected a semantic version tag such as v1.2.3")
		}
	}
	return githubRelease{Repository: strings.ToLower(repo), Tag: tag}, nil
}

func githubGet(ctx context.Context, client *http.Client, url string, max int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("GitHub request failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GitHub returned HTTP %d for %s", resp.StatusCode, req.URL.Path)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > max {
		return nil, fmt.Errorf("GitHub response exceeds %d bytes", max)
	}
	return data, nil
}

// GitHub's latest release may not exist for a repository that publishes only tags.
func (p *githubRelease) resolve(ctx context.Context, client *http.Client) error {
	requested := p.Tag
	var best *semver.Version
	for page := 1; ; page++ {
		url := fmt.Sprintf("https://api.github.com/repos/%s/tags?per_page=100&page=%d", p.Repository, page)
		data, err := githubGet(ctx, client, url, 2<<20)
		if err != nil {
			return err
		}
		var tags []struct {
			Name   string `json:"name"`
			Commit struct {
				SHA string `json:"sha"`
			} `json:"commit"`
		}
		if err := json.Unmarshal(data, &tags); err != nil {
			return fmt.Errorf("invalid GitHub tag response: %w", err)
		}
		for _, tag := range tags {
			if requested != "" && tag.Name != requested {
				continue
			}
			v, err := semver.StrictNewVersion(strings.TrimPrefix(tag.Name, "v"))
			if err != nil || (requested == "" && v.Prerelease() != "") || (best != nil && !v.GreaterThan(best)) {
				continue
			}
			best, p.Tag, p.Commit = v, tag.Name, tag.Commit.SHA
		}
		if len(tags) < 100 || requested != "" && best != nil {
			break
		}
	}
	if best == nil || !commitID.MatchString(p.Commit) {
		return fmt.Errorf("no matching GitHub tag with a valid commit for %s@%s", p.Repository, requested)
	}
	return nil
}

func (p *githubRelease) download(ctx context.Context, client *http.Client, dir string) error {
	data, err := githubGet(ctx, client, "https://github.com/"+p.Repository+"/archive/"+p.Commit+".zip", 64<<20)
	if err != nil {
		return err
	}
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return err
	}
	if len(z.File) > 10000 {
		return fmt.Errorf("plugin archive exceeds 10000 entries")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	var prefix string
	remaining := int64(256 << 20)
	for _, f := range z.File {
		if err := ctx.Err(); err != nil {
			return err
		}
		top, rel, ok := strings.Cut(f.Name, "/")
		if !ok || top == "" || top == "." || top == ".." || prefix != "" && prefix != top || strings.ContainsAny(f.Name, "\\:\x00") {
			return fmt.Errorf("expected one top-level archive directory")
		}
		prefix = top
		if !f.Mode().IsRegular() && f.Mode().Type() != fs.ModeDir {
			return fmt.Errorf("unsupported archive entry %q", f.Name)
		}
		if rel == "" && f.FileInfo().IsDir() {
			continue
		}
		rel = strings.TrimSuffix(rel, "/")
		if !fs.ValidPath(rel) || rel == "." {
			return fmt.Errorf("invalid archive path %q", rel)
		}
		for part := range strings.SplitSeq(rel, "/") {
			switch strings.ToLower(part) {
			case ".env", ".git", "go.mod", "go.work", "go.work.sum", "go.sum", "vendor", "node_modules":
				return fmt.Errorf("unsupported plugin path %q", rel)
			}
			if strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ") {
				return fmt.Errorf("invalid plugin path %q", rel)
			}
		}
		name, err := filepath.Localize(rel)
		if err != nil {
			return err
		}
		if f.FileInfo().IsDir() {
			continue
		}
		if f.UncompressedSize64 > uint64(remaining) {
			return fmt.Errorf("plugin exceeds 256 MiB unpacked")
		}
		remaining -= int64(f.UncompressedSize64)
		if err := extractPluginFile(root, name, f); err != nil {
			return err
		}
	}
	p.Digest, err = pluginDigest(dir)
	return err
}

func extractPluginFile(root *os.Root, name string, f *zip.File) error {
	if err := root.MkdirAll(filepath.Dir(name), 0755); err != nil {
		return err
	}
	src, err := f.Open()
	if err != nil {
		return err
	}
	defer src.Close()
	dst, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	_, err = io.Copy(dst, io.LimitReader(src, int64(f.UncompressedSize64)+1))
	closeErr := dst.Close()
	if err != nil {
		return err
	}
	return closeErr
}

// The same commit can have different ZIP compression. Hash the extracted tree.
func pluginDigest(dir string) (string, error) {
	return digestTree(dir, "")
}

func digestTree(dir, skipDir string) (string, error) {
	h := sha256.New()
	err := filepath.WalkDir(dir, func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if name == skipDir {
				return fs.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("unexpected file type at %s", name)
		}
		rel, err := filepath.Rel(dir, name)
		if err != nil {
			return err
		}
		f, err := os.Open(name)
		if err != nil {
			return err
		}
		defer f.Close()
		sum := sha256.New()
		if _, err := io.Copy(sum, f); err != nil {
			return err
		}
		fmt.Fprintf(h, "%q %x\n", filepath.ToSlash(rel), sum.Sum(nil))
		return nil
	})
	return fmt.Sprintf("%x", h.Sum(nil)), err
}
