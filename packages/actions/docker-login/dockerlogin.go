// Package dockerlogin logs registry credentials into the docker
// config that buildah, skopeo, apko and the docker CLI read, verifying them
// against the registry (Registry HTTP API v2): a replacement for
// docker/login-action on Forgejo Runner. The config is exported via
// DOCKER_CONFIG so later steps — and docker-push — pick the
// credentials up.
//
// Credentials come from explicit inputs, from a Forgejo Authorized
// Integration (an OIDC JWT fetched from the runner, used as the
// registry password) or, with no inputs at all, from the workflow's
// job token.
package dockerlogin

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"

	"git.mouse-lake.ts.net/packages/actions/internal/gha"
	"git.mouse-lake.ts.net/packages/actions/internal/oidc"
	"git.mouse-lake.ts.net/packages/actions/internal/registry"
)

// Inputs carries the action inputs; secrets arrive through the
// environment (Password from PASSWORD, GHCR from GHCR), the rest as
// command line flags.
type Inputs struct {
	Registry string
	Username string
	Password string
	Audience string
	GHCR     string
}

// Run logs in to the registry and exports the docker config directory.
func Run(ctx context.Context, c *gha.Context, log *slog.Logger, in Inputs) error {
	gha.Mask(in.Password)
	gha.Mask(in.GHCR)

	reg, username, password := in.Registry, in.Username, in.Password

	if in.Audience != "" && password == "" {
		// Authorized Integration mode: fetch an OIDC JWT from the
		// runner and use it as the registry password. Forgejo v16+
		// accepts the JWT in the basic-auth password field for its
		// container registry; the username is ignored.
		jwt, err := oidc.Token(ctx, log, c.IDTokenURL, c.IDTokenToken, in.Audience)
		if err != nil {
			return err
		}
		password = jwt
		gha.Mask(password)
		if username == "" {
			username = "jwt"
		}
		if reg == "" {
			if c.Host() == "" {
				return fmt.Errorf("registry input is required when GITHUB_SERVER_URL is not set")
			}
			reg = c.Host()
		}
		log.Info(fmt.Sprintf("using an authorized integration ID token (audience %s) to log in to %s", in.Audience, reg))
	}

	if reg == "" && username == "" && password == "" {
		// Zero-config mode: log in to the Forgejo instance the
		// workflow runs on, using the job token and the repository
		// owner.
		if c.Host() == "" || c.Token == "" {
			return fmt.Errorf("registry, username and password inputs are required")
		}
		reg = c.Host()
		username = gha.FirstNonEmpty(c.Owner(), c.Actor, "git")
		password = c.Token
		log.Info(fmt.Sprintf("no inputs given; logging in to %s as %s with GITHUB_TOKEN", reg, username))
	}
	if username == "" || password == "" {
		return fmt.Errorf("both username and password are required")
	}
	if reg == "" {
		reg = "docker.io"
	}

	configDir := os.Getenv("DOCKER_CONFIG")
	if configDir == "" {
		configDir = c.PrivateDir("docker")
	}
	if err := os.MkdirAll(configDir, 0o755); err != nil {
		return err
	}
	authfile := filepath.Join(configDir, "config.json")

	if err := login(ctx, authfile, reg, username, password, ""); err != nil {
		return err
	}

	// A second login when a GitHub PAT is given: store ghcr.io
	// credentials in the same config, which is what docker-push's
	// ghcr mirror reads. GHCR authenticates on the token alone, so
	// the username is cosmetic.
	if in.GHCR != "" && registry.Normalize(reg) != "ghcr.io" {
		ghcrUser := gha.FirstNonEmpty(c.Owner(), c.Actor, "ghcr")
		if err := login(ctx, authfile, "ghcr.io", ghcrUser, in.GHCR, "ghcr login"); err != nil {
			return err
		}
		log.Info("also logged in to ghcr.io as " + ghcrUser)
	}

	if err := c.ExportEnv("DOCKER_CONFIG", configDir); err != nil {
		return err
	}
	log.Info(fmt.Sprintf("logged in as %s; credentials in %s (DOCKER_CONFIG exported)", username, authfile))
	return nil
}

// login verifies the credentials against the registry and stores
// them in authfile. label names the operation in the error ("" means
// "login to <registry>").
func login(ctx context.Context, authfile, reg, username, password, label string) error {
	if label == "" {
		label = "login to " + reg
	}
	if err := registry.Login(ctx, authfile, reg, username, password); err != nil {
		return fmt.Errorf("%s failed: %w", label, err)
	}
	return nil
}
