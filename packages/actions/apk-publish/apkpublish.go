// Package apkpublish publishes apk files to a Forgejo Alpine registry,
// links them to the workflow's repository and checks them by downloading
// them again.
package apkpublish

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"git.mouse-lake.ts.net/packages/actions/internal/gha"
	"git.mouse-lake.ts.net/packages/actions/internal/pkgreg"
)

// Inputs carries the action inputs; the token arrives through the
// environment (TOKEN) so it never shows in argv.
type Inputs struct {
	Files      string
	Repository string
	Recipe     string
	Publish    string
	Link       string
	Token      string
	Audience   string
}

type apk struct {
	path string
	arch string
	name string // file name
}

// Run resolves the registry and publishes the files.
func Run(ctx context.Context, c *gha.Context, log *slog.Logger, in Inputs) error {
	repo := strings.TrimSuffix(strings.TrimSpace(in.Repository), "/")
	if repo == "" {
		recipe, err := os.ReadFile(c.ResolvePath(gha.FirstNonEmpty(in.Recipe, "melange.yaml")))
		if err != nil {
			return fmt.Errorf("no repository input and no recipe to read it from: %w", err)
		}
		if repo, err = repositoryFrom(string(recipe), c.ServerURL+"/api/packages/"+c.Owner()+"/alpine/"); err != nil {
			return err
		}
	}
	owner, err := ownerOf(repo)
	if err != nil {
		return err
	}
	if err := c.Output("repository", repo); err != nil {
		return err
	}
	log.Info("repository: " + repo)
	if !gha.Truthy(in.Publish, true) {
		return nil
	}

	apks, err := findFiles(c, in.Files)
	if err != nil {
		return err
	}
	client, err := pkgreg.New(ctx, c, log, in.Token, in.Audience)
	if err != nil {
		return err
	}
	fileURL := func(a apk) string { return repo + "/" + a.arch + "/" + url.PathEscape(a.name) }

	for _, a := range apks {
		if err := client.Replace(ctx, repo, fileURL(a), a.path); err != nil {
			return err
		}
		log.Info("uploaded " + a.name)
	}
	if gha.Truthy(in.Link, true) {
		_, name, _ := strings.Cut(c.Repository, "/")
		if name == "" || c.APIURL == "" {
			return fmt.Errorf("cannot link packages outside of a workflow; set link to false")
		}
		for _, a := range apks {
			pkg, err := packageName(a.name)
			if err != nil {
				return err
			}
			// 400 means the package is already linked.
			link := fmt.Sprintf("%s/packages/%s/alpine/%s/-/link/%s", strings.TrimSuffix(c.APIURL, "/"), owner, url.PathEscape(pkg), url.PathEscape(name))
			if err := client.Post(ctx, link, http.StatusCreated, http.StatusBadRequest); err != nil {
				return err
			}
			log.Info(fmt.Sprintf("linked %s to %s", pkg, c.Repository))
		}
	}
	for _, a := range apks {
		if err := client.Verify(ctx, fileURL(a), a.path); err != nil {
			return err
		}
		log.Info("published " + a.name)
	}
	return nil
}

var urlPattern = regexp.MustCompile(`https?://[^\s"']+`)
var releasePattern = regexp.MustCompile(`^v[0-9]+\.[0-9]+/main$`)

// repositoryFrom returns the one registry below base that a recipe lists.
func repositoryFrom(recipe, base string) (string, error) {
	var found []string
	for _, u := range urlPattern.FindAllString(recipe, -1) {
		if rest, ok := strings.CutPrefix(u, base); ok && strings.HasSuffix(rest, "/main") && !slices.Contains(found, u) {
			found = append(found, u)
		}
	}
	if len(found) != 1 || !releasePattern.MatchString(strings.TrimPrefix(found[0], base)) {
		return "", fmt.Errorf("the recipe must list exactly one %svX.Y/main repository, found: %s",
			base, gha.FirstNonEmpty(strings.Join(found, " "), "none"))
	}
	return found[0], nil
}

// ownerOf returns the package owner in a registry URL.
func ownerOf(repo string) (string, error) {
	_, rest, ok := strings.Cut(repo, "/api/packages/")
	parts := strings.Split(rest, "/")
	if !ok || len(parts) != 4 || parts[0] == "" || parts[1] != "alpine" {
		return "", fmt.Errorf("%q is not an Alpine registry URL (<server>/api/packages/<owner>/alpine/<branch>/<repository>)", repo)
	}
	return parts[0], nil
}

// findFiles expands the files input. The architecture is the name of the
// directory a file is in, as melange lays them out.
func findFiles(c *gha.Context, in string) ([]apk, error) {
	var out []apk
	for pattern := range strings.FieldsSeq(gha.FirstNonEmpty(strings.TrimSpace(in), "dist/*/*.apk")) {
		matches, err := filepath.Glob(c.ResolvePath(pattern))
		if err != nil {
			return nil, fmt.Errorf("files pattern %q: %w", pattern, err)
		}
		if len(matches) == 0 {
			return nil, fmt.Errorf("no files match %s", pattern)
		}
		for _, m := range matches {
			out = append(out, apk{path: m, arch: filepath.Base(filepath.Dir(m)), name: filepath.Base(m)})
		}
	}
	return out, nil
}

// packageName strips the version and revision: a-b-1.2-r3.apk is a-b.
func packageName(file string) (string, error) {
	parts := strings.Split(strings.TrimSuffix(file, ".apk"), "-")
	if len(parts) < 3 {
		return "", fmt.Errorf("%s is not named <package>-<version>-r<epoch>.apk", file)
	}
	return strings.Join(parts[:len(parts)-2], "-"), nil
}
