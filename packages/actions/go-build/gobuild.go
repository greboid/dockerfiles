// Package gobuild compiles a Go module checked out in the workspace
// with the static-build flags shared by the other actions: netgo and
// osusergo build tags, -a, -trimpath, CGO disabled by default and
// ldflags that strip and statically link the result. It runs in a
// container whose image ships the Go toolchain, so no setup step is
// needed; caches are kept in the workspace via internal/gotool.
package gobuild

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"git.mouse-lake.ts.net/packages/actions/internal/gha"
	"git.mouse-lake.ts.net/packages/actions/internal/gotool"
)

// Inputs carries the action inputs.
type Inputs struct {
	Cgo      string
	Ldflags  string
	Packages string
	Output   string
	// Path is the module's directory, relative to the workspace.
	Path string
}

// Run builds the module and reports the binary path.
func Run(ctx context.Context, c *gha.Context, log *slog.Logger, in Inputs) error {
	module := c.ResolvePath(gha.FirstNonEmpty(in.Path, "."))
	if err := gotool.RequiresGoMod(module, "go-build compiles"); err != nil {
		return err
	}

	goBin, err := gotool.Find()
	if err != nil {
		return err
	}
	gotool.Version(log, goBin)

	output := in.Output
	if output == "" {
		// default to the last path element of the module path in go.mod
		name, err := gotool.ModuleName(filepath.Join(module, "go.mod"))
		if err != nil {
			return err
		}
		output = name[strings.LastIndexByte(name, '/')+1:]
		log.Info(fmt.Sprintf("no output given; deriving %q from go.mod", output))
	}
	if !filepath.IsAbs(output) {
		output = filepath.Join(c.Workspace, output)
	}
	if dir := filepath.Dir(output); dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}

	ldflags := in.Ldflags
	if ldflags == "" {
		ldflags = `-w -extldflags "-static" -buildid=.`
	}
	cgo := 0
	if gha.Truthy(in.Cgo, false) {
		cgo = 1
	}

	packages := strings.Fields(in.Packages)
	if len(packages) == 0 {
		packages = []string{"."}
		log.Info("no packages given; building the module root package")
	}

	env := gotool.WithoutEnvKey(gotool.CommandEnv(c), "CGO_ENABLED")
	env = append(env, fmt.Sprintf("CGO_ENABLED=%d", cgo))

	args := append([]string{"build",
		"-tags", "netgo,osusergo",
		"-a",
		"-trimpath",
		"-ldflags=" + ldflags,
		"-o", output,
	}, packages...)
	log.Info(fmt.Sprintf("go build -tags netgo,osusergo -a -trimpath -ldflags=%s -o %s %s (CGO_ENABLED=%d)", ldflags, output, strings.Join(packages, " "), cgo))

	cmd := exec.CommandContext(ctx, goBin, args...)
	cmd.Dir = module
	cmd.Env = env
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return err
	}

	if err := c.Output("binary", output); err != nil {
		return err
	}
	log.Info("built " + output)
	return nil
}
