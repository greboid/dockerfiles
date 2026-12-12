// Command apko-publish builds an apko image and publishes it under the
// containers organisation's tag scheme: <version>-alpine<release> and
// latest, optionally mirrored to a second registry.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path"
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
in the config's repository URLs.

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
}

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
	fs.BoolVar(&o.build, "build", false, "build <name>:pr into image.tar instead of publishing")
	fs.BoolVar(&o.dryRun, "n", false, "print the apko command instead of running it")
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

func apkoArgs(o options, getenv func(string) string, now time.Time, warn io.Writer) ([]string, error) {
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
	var cfg apkoConfig
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("parse %s: %w", o.config, err)
	}

	argv := []string{"publish"}
	if o.build {
		argv[0] = "build"
	}
	if o.key != "" {
		argv = append(argv, "-k", o.key)
	}
	argv = append(argv, o.config)

	if o.build {
		return append(argv, name+":pr", "image.tar"), nil
	}

	version, err := versionTag(cfg, o.versionFrom, now)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", o.config, err)
	}
	argv = append(argv, image+":"+version, image+":latest")
	if o.mirror != "" {
		if getenv("GH_USERNAME") != "" && getenv("GH_TOKEN") != "" {
			m := strings.TrimSuffix(o.mirror, "/") + "/" + name
			argv = append(argv, m+":"+version, m+":latest")
		} else {
			fmt.Fprintf(warn, "GH_USERNAME/GH_TOKEN not set; skipping %s mirror\n", o.mirror)
		}
	}
	return argv, nil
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
