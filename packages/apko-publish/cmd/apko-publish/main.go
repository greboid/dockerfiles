// Command apko-publish builds an apko image and publishes it under the
// containers organisation's tag scheme: <version>-alpine<release> and
// latest, or given tags, optionally mirrored to a second registry.
package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"

	"go.yaml.in/yaml/v4"
)

const usage = `usage: apko-publish [options]

Publishes the image described by apko.yaml to
<host of GITHUB_SERVER_URL>/<GITHUB_REPOSITORY> with the tags
<version>-alpine<release> and latest. <version> is today's UTC date as
YYYY.M.D unless -version-from is given; <release> is the Alpine release
in the config's repository URLs. -tag replaces both tags.

-override swaps a package's pin and -repository-append adds a repository,
for example to build a dev image from a dev package repository. Overrides
are written to .apko-publish.yaml next to the config, which apko then
builds.

Options:
`

type options struct {
	config      string
	image       string
	mirror      string
	versionFrom string
	key         string
	build       bool
	dryRun      bool
	tags        []string
	overrides   []string
	repos       []string
}

// overrideFile is written next to the config so relative paths still resolve.
const overrideFile = ".apko-publish.yaml"

type apkoConfig struct {
	Contents struct {
		Repositories []string `yaml:"repositories"`
		Packages     []string `yaml:"packages"`
	} `yaml:"contents"`
}

var alpineRelease = regexp.MustCompile(`/alpine/v(\d+\.\d+)/`)

func main() {
	os.Exit(run(os.Args[1:], os.Getenv, time.Now().UTC(), os.Stdout, os.Stderr))
}

func run(args []string, getenv func(string) string, now time.Time, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("apko-publish", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {
		fmt.Fprint(stderr, usage)
		fs.PrintDefaults()
	}
	var o options
	fs.StringVar(&o.config, "config", "apko.yaml", "apko config file")
	fs.StringVar(&o.image, "image", "", "image repository (default <host of GITHUB_SERVER_URL>/<GITHUB_REPOSITORY>)")
	fs.StringVar(&o.mirror, "mirror", "", "also publish to <mirror>/<image name> when GH_USERNAME and GH_TOKEN are set")
	fs.StringVar(&o.versionFrom, "version-from", "", "take <version> from this package's pin in the config instead of the date")
	fs.StringVar(&o.key, "key", getenv("ORG_KEY"), "extra keyring file passed to apko -k (default $ORG_KEY)")
	fs.BoolVar(&o.build, "build", false, "build <name>:pr for this machine's architecture into image.tar instead of publishing")
	fs.BoolVar(&o.dryRun, "n", false, "print the apko command instead of running it")
	fs.Func("tag", "publish this tag instead of <version>-alpine<release> and latest (repeatable)", appendTo(&o.tags))
	fs.Func("override", "replace the pin of a package in contents.packages, as <package>=<version> (repeatable)", appendTo(&o.overrides))
	fs.Func("repository-append", "extra package repository passed to apko -r (repeatable)", appendTo(&o.repos))
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() != 0 {
		fs.Usage()
		return 2
	}

	argv, err := apkoArgs(o, getenv, now, stderr)
	if err != nil {
		fmt.Fprintf(stderr, "apko-publish: %v\n", err)
		return 1
	}
	if o.dryRun {
		fmt.Fprintln(stdout, strings.Join(append([]string{"apko"}, argv...), " "))
		return 0
	}
	bin, err := exec.LookPath("apko")
	if err != nil {
		fmt.Fprintf(stderr, "apko-publish: %v\n", err)
		return 1
	}
	fmt.Fprintln(stderr, strings.Join(append([]string{"apko"}, argv...), " "))
	err = syscall.Exec(bin, append([]string{"apko"}, argv...), os.Environ())
	fmt.Fprintf(stderr, "apko-publish: exec %s: %v\n", bin, err)
	return 1
}

func appendTo(list *[]string) func(string) error {
	return func(v string) error {
		if strings.TrimSpace(v) == "" {
			return errors.New("empty value")
		}
		*list = append(*list, v)
		return nil
	}
}

func apkoArgs(o options, getenv func(string) string, now time.Time, warn io.Writer) ([]string, error) {
	if o.build && len(o.tags) > 0 {
		return nil, errors.New("-tag cannot be used with -build")
	}
	image := o.image
	if image == "" {
		var err error
		if image, err = workflowImage(getenv); err != nil {
			return nil, err
		}
	}
	name := path.Base(image)

	data, err := os.ReadFile(o.config)
	if err != nil {
		return nil, err
	}
	config := o.config
	if len(o.overrides) > 0 {
		if data, err = override(data, o.overrides); err != nil {
			return nil, fmt.Errorf("%s: %w", o.config, err)
		}
		config = filepath.Join(filepath.Dir(o.config), overrideFile)
		if err := os.WriteFile(config, data, 0o644); err != nil {
			return nil, err
		}
	}
	var cfg apkoConfig
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("parse %s: %w", o.config, err)
	}

	argv := []string{"publish"}
	if o.build {
		argv = []string{"build", "--arch", "host"}
	}
	if o.key != "" {
		argv = append(argv, "-k", o.key)
	}
	for _, r := range o.repos {
		argv = append(argv, "-r", r)
	}
	argv = append(argv, config)

	if o.build {
		return append(argv, name+":pr", "image.tar"), nil
	}

	tags := o.tags
	if len(tags) == 0 {
		version, err := versionTag(cfg, o.versionFrom, now)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", o.config, err)
		}
		tags = []string{version, "latest"}
	}
	for _, t := range tags {
		argv = append(argv, image+":"+t)
	}
	if o.mirror != "" {
		if getenv("GH_USERNAME") != "" && getenv("GH_TOKEN") != "" {
			m := strings.TrimSuffix(o.mirror, "/") + "/" + name
			for _, t := range tags {
				argv = append(argv, m+":"+t)
			}
		} else {
			fmt.Fprintf(warn, "GH_USERNAME/GH_TOKEN not set; skipping %s mirror\n", o.mirror)
		}
	}
	return argv, nil
}

// override replaces the contents.packages entry of each <package>=<version>
// with that pin. The replacement drops any @tag of the old entry, so the
// package may come from any repository.
func override(data []byte, overrides []string) ([]byte, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	pkgs := lookup(lookup(&doc, "contents"), "packages")
	if pkgs == nil || pkgs.Kind != yaml.SequenceNode {
		return nil, errors.New("no contents.packages list")
	}
	for _, ov := range overrides {
		name, version, ok := strings.Cut(ov, "=")
		if !ok || name == "" || version == "" {
			return nil, fmt.Errorf("override %q is not <package>=<version>", ov)
		}
		found := false
		for _, item := range pkgs.Content {
			if item.Kind == yaml.ScalarNode && packageOf(item.Value) == name {
				item.Value, found = ov, true
			}
		}
		if !found {
			return nil, fmt.Errorf("no %s in contents.packages to override", name)
		}
	}
	var out bytes.Buffer
	enc := yaml.NewEncoder(&out)
	enc.SetIndent(2)
	if err := enc.Encode(&doc); err != nil {
		return nil, err
	}
	return out.Bytes(), enc.Close()
}

// packageOf returns the package name of a contents.packages entry such as
// name=1.0-r0@tag, name>1 or name.
func packageOf(entry string) string {
	if i := strings.IndexAny(entry, "=<>~@"); i >= 0 {
		return entry[:i]
	}
	return entry
}

// lookup returns the value of key in a mapping node, or nil.
func lookup(n *yaml.Node, key string) *yaml.Node {
	if n != nil && n.Kind == yaml.DocumentNode && len(n.Content) == 1 {
		n = n.Content[0]
	}
	if n == nil || n.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value == key {
			return n.Content[i+1]
		}
	}
	return nil
}

func workflowImage(getenv func(string) string) (string, error) {
	server, repo := getenv("GITHUB_SERVER_URL"), getenv("GITHUB_REPOSITORY")
	if server == "" || repo == "" {
		return "", errors.New("GITHUB_SERVER_URL and GITHUB_REPOSITORY are not set; pass -image")
	}
	u, err := url.Parse(server)
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("GITHUB_SERVER_URL %q has no host", server)
	}
	return strings.ToLower(u.Host + "/" + repo), nil
}

func versionTag(cfg apkoConfig, versionFrom string, now time.Time) (string, error) {
	release := ""
	for _, r := range cfg.Contents.Repositories {
		m := alpineRelease.FindStringSubmatch(r)
		if m == nil {
			continue
		}
		if release != "" && release != m[1] {
			return "", fmt.Errorf("repositories mix Alpine releases %s and %s", release, m[1])
		}
		release = m[1]
	}
	if release == "" {
		return "", errors.New("no Alpine release found in contents.repositories")
	}

	version := fmt.Sprintf("%d.%d.%d", now.Year(), now.Month(), now.Day())
	if versionFrom != "" {
		v, err := pinnedVersion(cfg, versionFrom)
		if err != nil {
			return "", err
		}
		version = v
	}
	return version + "-alpine" + release, nil
}

func pinnedVersion(cfg apkoConfig, pkg string) (string, error) {
	for _, p := range cfg.Contents.Packages {
		n, v, ok := strings.Cut(p, "=")
		if !ok || n != pkg {
			continue
		}
		if i := strings.LastIndex(v, "-r"); i > 0 {
			v = v[:i]
		}
		if v == "" {
			break
		}
		return v, nil
	}
	return "", fmt.Errorf("no %s=<version> pin in contents.packages", pkg)
}
