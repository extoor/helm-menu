package main

// The release descriptions can come from a Forgejo (or Gitea) repository through its API instead of a local
// checkout: only <folder>/helm.yaml and <group>/<folder>/helm.yaml are downloaded, plus the Argo CD Application
// manifest a release names in argocd.application (values files are listed, not downloaded: --serve needs only their
// names). Each commit goes to its own folder <dir>/<sha>; <dir>/current
// points at the newest one, so the page can show the commit.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// EnvForgejoToken holds the API token (scope read:repository) for --forgejo.
const EnvForgejoToken = "HELM_MENU_FORGEJO_TOKEN"

// ForgejoSource mirrors the helm.yaml files of one repository ref into a local folder.
type ForgejoSource struct {
	BaseURL string // e.g. https://git.example.org
	Owner   string
	Repo    string
	Ref     string // branch, tag or commit
	Path    string // folder inside the repo that holds the release folders ("" = repo root)
	Token   string
	Dir     string // local folder for the copies

	client *http.Client
	last   string // commit of the current copy
}

// NewForgejoSource parses "owner/repo" and prepares the local folder. The token is trimmed: a token file
// (a Secret made with --from-file) often ends with a newline.
func NewForgejoSource(baseURL, repo, ref, sub, token, dir string) (*ForgejoSource, error) {
	owner, name, ok := strings.Cut(repo, "/")
	if !ok || owner == "" || name == "" || strings.Contains(name, "/") {
		return nil, fmt.Errorf("--forgejo-repo: want owner/repo, got %q", repo)
	}
	if ref == "" {
		ref = "main"
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	return &ForgejoSource{BaseURL: strings.TrimRight(baseURL, "/"), Owner: owner, Repo: name, Ref: ref,
		Path: strings.Trim(sub, "/"), Token: strings.TrimSpace(token), Dir: dir, client: &http.Client{Timeout: 60 * time.Second}}, nil
}

// Root is the folder to scan (inside the current copy).
func (f *ForgejoSource) Root() string {
	return filepath.Join(f.Dir, "current", filepath.FromSlash(f.Path))
}

func (f *ForgejoSource) api(p string) string {
	return fmt.Sprintf("%s/api/v1/repos/%s/%s/%s", f.BaseURL, url.PathEscape(f.Owner), url.PathEscape(f.Repo), p)
}

func (f *ForgejoSource) get(ctx context.Context, u string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	if f.Token != "" {
		req.Header.Set("Authorization", "token "+f.Token)
	}
	start := time.Now()
	where := strings.TrimPrefix(strings.SplitN(u, "?", 2)[0], f.BaseURL) // the path only; the token is a header
	resp, err := f.client.Do(req)
	if err != nil {
		lg("forgejo").Debug("request failed", "path", where, "err", err)
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	lg("forgejo").Debug("request", "path", where, "status", resp.StatusCode, "bytes", len(body),
		"duration", time.Since(start).Round(time.Millisecond))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		// the URL without the query; the token is never part of it
		return nil, fmt.Errorf("forgejo %s: HTTP %d", strings.SplitN(u, "?", 2)[0], resp.StatusCode)
	}
	return body, nil
}

// commit resolves the ref: a branch, else the ref itself (a tag or a commit).
func (f *ForgejoSource) commit(ctx context.Context) (string, error) {
	body, err := f.get(ctx, f.api("branches/"+url.PathEscape(f.Ref)))
	if err != nil {
		if shaRe.MatchString(f.Ref) {
			return f.Ref, nil
		}
		return "", err
	}
	var b struct {
		Commit struct {
			ID string `json:"id"`
		} `json:"commit"`
	}
	if err := json.Unmarshal(body, &b); err != nil {
		return "", err
	}
	if !shaRe.MatchString(b.Commit.ID) {
		return "", fmt.Errorf("forgejo: branch %s has no commit id", f.Ref)
	}
	return b.Commit.ID, nil
}

// tree lists every file of the commit (the API pages long trees).
func (f *ForgejoSource) tree(ctx context.Context, sha string) ([]string, error) {
	var files []string
	for page := 1; ; page++ {
		body, err := f.get(ctx, f.api(fmt.Sprintf("git/trees/%s?recursive=true&per_page=1000&page=%d", sha, page)))
		if err != nil {
			return nil, err
		}
		var t struct {
			Tree []struct {
				Path string `json:"path"`
				Type string `json:"type"`
			} `json:"tree"`
			Truncated  bool `json:"truncated"`
			TotalCount int  `json:"total_count"`
		}
		if err := json.Unmarshal(body, &t); err != nil {
			return nil, err
		}
		for _, e := range t.Tree {
			if e.Type == "blob" {
				files = append(files, e.Path)
			}
		}
		if !t.Truncated || len(t.Tree) == 0 || page >= 1000 {
			return files, nil
		}
	}
}

// wanted picks the files Discover reads: helm.yaml and values files one or two folders deep below the prefix.
func wanted(files []string, prefix string) (descriptors, values []string) {
	for _, p := range files {
		rel := p
		if prefix != "" {
			var ok bool
			if rel, ok = strings.CutPrefix(p, prefix+"/"); !ok {
				continue
			}
		}
		parts := strings.Split(rel, "/")
		if len(parts) < 2 || len(parts) > 3 || skipDir(parts[0]) {
			continue
		}
		switch base := parts[len(parts)-1]; {
		case base == DescriptorFile:
			descriptors = append(descriptors, p)
		case valuesRe.MatchString(base):
			values = append(values, p)
		}
	}
	return descriptors, values
}

// Sync downloads the helm.yaml files of the newest commit, if it changed. Returns the commit.
func (f *ForgejoSource) Sync(ctx context.Context) (string, error) {
	start := time.Now()
	sha, err := f.commit(ctx)
	if err != nil {
		return f.last, err
	}
	if sha == f.last {
		lg("forgejo").Debug("unchanged", "repo", f.Owner+"/"+f.Repo, "ref", f.Ref, "commit", short(sha))
		return sha, nil
	}
	files, err := f.tree(ctx, sha)
	if err != nil {
		return f.last, err
	}
	descs, vals := wanted(files, f.Path)
	if len(descs) == 0 {
		return f.last, fmt.Errorf("forgejo: no <folder>/%s in %s/%s@%s/%s", DescriptorFile, f.Owner, f.Repo, f.Ref, f.Path)
	}
	tmp, err := os.MkdirTemp(f.Dir, ".sync-")
	if err != nil {
		return f.last, err
	}
	defer os.RemoveAll(tmp) // left only on failure: a finished copy is renamed away
	inTree := make(map[string]bool, len(files))
	for _, p := range files {
		inTree[p] = true
	}
	download := func(p string) ([]byte, error) {
		var segs []string
		for _, s := range strings.Split(p, "/") {
			segs = append(segs, url.PathEscape(s))
		}
		body, err := f.get(ctx, f.api("raw/"+strings.Join(segs, "/")+"?ref="+sha))
		if err != nil {
			return nil, err
		}
		return body, writeMirror(tmp, p, body)
	}
	var apps []string
	for _, p := range descs {
		body, err := download(p)
		if err != nil {
			return f.last, err
		}
		apps = append(apps, argoManifests(p, body, inTree)...)
	}
	for _, p := range apps {
		if _, err := download(p); err != nil {
			return f.last, err
		}
	}
	for _, p := range vals {
		if err := writeMirror(tmp, p, nil); err != nil { // names only: --serve does not read values
			return f.last, err
		}
	}
	dst := filepath.Join(f.Dir, sha)
	_ = os.RemoveAll(dst)
	if err := os.Rename(tmp, dst); err != nil {
		return f.last, err
	}
	link := filepath.Join(f.Dir, "current")
	next := link + ".next"
	_ = os.Remove(next)
	if err := os.Symlink(sha, next); err != nil {
		return f.last, err
	}
	if err := os.Rename(next, link); err != nil {
		return f.last, err
	}
	if f.last != "" {
		_ = os.RemoveAll(filepath.Join(f.Dir, f.last))
	}
	lg("forgejo").Info("synced", "repo", f.Owner+"/"+f.Repo, "ref", f.Ref, "path", f.Path, "commit", short(sha),
		"previous", short(f.last), "descriptors", len(descs), "applications", len(apps), "values", len(vals), "duration", time.Since(start).Round(time.Millisecond))
	f.last = sha
	return sha, nil
}

// argoManifests lists the Argo CD Application manifests the releases of one helm.yaml name (argocd.application),
// as repository paths. Only a plain file name in the same folder that exists in the commit; anything else is left
// out here and reported by Discover (loadArgoCD), as for a local checkout. A helm.yaml that does not parse is left
// to Discover too.
func argoManifests(desc string, body []byte, inTree map[string]bool) []string {
	var d Descriptor
	if yaml.Unmarshal(body, &d) != nil {
		return nil
	}
	var out []string
	seen := map[string]bool{}
	for _, r := range d.Releases {
		if r.ArgoCD == nil {
			continue
		}
		a := r.ArgoCD.Application
		if a == "" || strings.Contains(a, "..") || strings.HasPrefix(a, "/") || strings.Contains(a, "\\") {
			continue
		}
		p := path.Join(path.Dir(desc), a)
		if !inTree[p] || seen[p] {
			continue
		}
		seen[p] = true
		out = append(out, p)
	}
	return out
}

func short(sha string) string {
	if len(sha) > 12 {
		return sha[:12]
	}
	return sha
}

func writeMirror(dir, p string, body []byte) error {
	clean := path.Clean("/" + p)[1:] // no ".." out of the folder
	dst := filepath.Join(dir, filepath.FromSlash(clean))
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	return os.WriteFile(dst, body, 0o644)
}
