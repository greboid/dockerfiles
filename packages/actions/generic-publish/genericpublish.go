// Package genericpublish publishes files to the Forgejo generic package
// registry and checks them by downloading them again.
package genericpublish

import (
	"context"
	"fmt"
	"log/slog"
	"net/url"
	"path/filepath"
	"strings"

	"git.mouse-lake.ts.net/packages/actions/internal/gha"
	"git.mouse-lake.ts.net/packages/actions/internal/pkgreg"
)

// What to do when a file already exists in the version.
const (
	onConflictError    = "error"
	onConflictReplace  = "replace"
	onConflictRevision = "revision"
)

const maxRevision = 20

// Inputs carries the action inputs; the token arrives through the
// environment (TOKEN) so it never shows in argv.
type Inputs struct {
	Package    string
	Version    string
	Files      string
	Owner      string
	OnConflict string
	Token      string
	Audience   string
}

type file struct {
	path string
	name string // published name; {version} stands for the version
}

// Run publishes the files and reports the version they ended up in.
func Run(ctx context.Context, c *gha.Context, log *slog.Logger, in Inputs) error {
	if in.Package == "" || in.Version == "" {
		return fmt.Errorf("the package and version inputs are required")
	}
	mode := gha.FirstNonEmpty(in.OnConflict, onConflictError)
	if mode != onConflictError && mode != onConflictReplace && mode != onConflictRevision {
		return fmt.Errorf("on-conflict must be error, replace or revision, got %q", mode)
	}
	owner := gha.FirstNonEmpty(in.Owner, c.Owner())
	if owner == "" || c.ServerURL == "" {
		return fmt.Errorf("no owner or server URL; run inside a workflow")
	}
	files, err := parseFiles(c, in.Files)
	if err != nil {
		return err
	}
	client, err := pkgreg.New(ctx, c, log, in.Token, in.Audience)
	if err != nil {
		return err
	}

	p := &publisher{
		client: client,
		log:    log,
		base:   fmt.Sprintf("%s/api/packages/%s/generic/%s", c.ServerURL, url.PathEscape(owner), url.PathEscape(in.Package)),
	}
	version := in.Version
	if mode == onConflictRevision {
		// The first file claims the version; the rest must then be new.
		if version, err = p.claim(ctx, in.Version, files[0]); err != nil {
			return err
		}
		mode = onConflictError
	} else if err := p.upload(ctx, version, files[0], mode); err != nil {
		return err
	}
	for _, f := range files[1:] {
		if err := p.upload(ctx, version, f, mode); err != nil {
			return err
		}
	}
	for _, f := range files {
		if err := client.Verify(ctx, p.url(version, f), f.path); err != nil {
			return err
		}
		log.Info("published " + p.url(version, f))
	}
	return c.Output("version", version)
}

type publisher struct {
	client *pkgreg.Client
	log    *slog.Logger
	base   string
}

func (p *publisher) url(version string, f file) string {
	return p.base + "/" + url.PathEscape(version) + "/" + url.PathEscape(strings.ReplaceAll(f.name, "{version}", version))
}

// claim uploads f into version, or the first of version-r2, version-r3...
// that does not hold it yet.
func (p *publisher) claim(ctx context.Context, version string, f file) (string, error) {
	candidate := version
	for rev := 2; ; rev++ {
		err := p.client.Upload(ctx, p.url(candidate, f), f.path)
		if !pkgreg.IsConflict(err) {
			return candidate, err
		}
		if rev > maxRevision {
			return "", fmt.Errorf("no free revision of %s within %d", version, maxRevision)
		}
		next := fmt.Sprintf("%s-r%d", version, rev)
		p.log.Info(fmt.Sprintf("version %s exists; trying %s", candidate, next))
		candidate = next
	}
}

func (p *publisher) upload(ctx context.Context, version string, f file, mode string) error {
	u := p.url(version, f)
	err := p.client.Upload(ctx, u, f.path)
	if !pkgreg.IsConflict(err) {
		return err
	}
	same, serr := p.client.Same(ctx, u, f.path)
	if serr != nil {
		return serr
	}
	if same {
		p.log.Info(u + " already holds this file")
		return nil
	}
	if mode == onConflictReplace {
		return p.client.Replace(ctx, u, u, f.path)
	}
	return err
}

// parseFiles turns whitespace-separated "path" or "name=path" entries
// into uploads. Paths may be globs; a renamed one must match one file.
func parseFiles(c *gha.Context, in string) ([]file, error) {
	var out []file
	seen := map[string]bool{}
	for field := range strings.FieldsSeq(in) {
		name, pattern, renamed := strings.Cut(field, "=")
		if !renamed {
			name, pattern = "", field
		}
		if pattern == "" || renamed && (name == "" || strings.ContainsAny(name, `/\`)) {
			return nil, fmt.Errorf("invalid files entry %q; use path or name=path", field)
		}
		matches, err := filepath.Glob(c.ResolvePath(pattern))
		if err != nil {
			return nil, fmt.Errorf("files pattern %q: %w", pattern, err)
		}
		if len(matches) == 0 {
			return nil, fmt.Errorf("no files match %s", pattern)
		}
		if renamed && len(matches) > 1 {
			return nil, fmt.Errorf("%s matches %d files; a renamed entry must match one", pattern, len(matches))
		}
		for _, m := range matches {
			f := file{path: m, name: gha.FirstNonEmpty(name, filepath.Base(m))}
			if seen[f.name] {
				return nil, fmt.Errorf("two files are named %q", f.name)
			}
			seen[f.name] = true
			out = append(out, f)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("the files input is required")
	}
	return out, nil
}
