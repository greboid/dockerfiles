// Authentication of git CLI invocations against the workflow
// instance, without persisting the token: it never touches
// .git/config or argv, so later git calls have no credentials to
// piggyback on and nothing leaks through them.
//
// For static tokens the action binary is its own GIT_ASKPASS helper: git
// runs it again to answer its username/password prompts (see Askpass),
// so the image needs no shell. An Authorized Integration JWT is instead
// sent as an HTTP Bearer header (http.extraheader exported through
// GIT_CONFIG_*, git 2.31+), the way Forgejo's git endpoint expects
// JWTs to be presented.
package gitcmd

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"strings"

	"git.mouse-lake.ts.net/packages/actions/internal/gha"
	"git.mouse-lake.ts.net/packages/actions/internal/oidc"
)

// Auth carries git authentication for one action run.
type Auth struct {
	env []string // environment additions for git invocations
}

// Credentials handed to the askpass invocation of this binary.
const (
	askpassUsernameEnv = "ACTION_GIT_ASKPASS_USERNAME"
	askpassPasswordEnv = "ACTION_GIT_ASKPASS_PASSWORD"
)

// Setup resolves the authentication token — the explicit token input,
// an authorized-integration ID token minted for audience, then the job
// token — masks it, and prepares the environment additions that
// authenticate git CLI invocations. The calling binary's main must
// start with Askpass.
func Setup(ctx context.Context, c *gha.Context, log *slog.Logger, token, audience, username string) (*Auth, error) {
	bearer := false
	if token == "" && audience != "" {
		jwt, err := oidc.Token(ctx, log, c.IDTokenURL, c.IDTokenToken, audience)
		if err != nil {
			return nil, err
		}
		token = jwt
		bearer = true
	}
	if token == "" {
		token = c.Token
	}
	if token == "" {
		return nil, fmt.Errorf("no token for git authentication; set the token or audience input (or provide GITHUB_TOKEN/GITEA_TOKEN)")
	}
	if username == "" {
		username = c.Actor
	}
	if username == "" {
		username = "x-access-token"
	}
	gha.Mask(token)

	env := []string{"GIT_TERMINAL_PROMPT=0"}
	a := &Auth{env: env}
	if bearer {
		// Export http.extraheader through the numbered GIT_CONFIG_*
		// channel, honoring whatever entries the environment already
		// carries.
		n, _ := strconv.Atoi(os.Getenv("GIT_CONFIG_COUNT"))
		a.env = append(a.env,
			"GIT_CONFIG_COUNT="+strconv.Itoa(n+1),
			"GIT_CONFIG_KEY_"+strconv.Itoa(n)+"=http.extraheader",
			"GIT_CONFIG_VALUE_"+strconv.Itoa(n)+"=Authorization: Bearer "+token,
		)
		return a, nil
	}

	exe, err := os.Executable()
	if err != nil {
		return nil, fmt.Errorf("locate the askpass helper: %w", err)
	}
	a.env = append(a.env,
		"GIT_ASKPASS="+exe,
		askpassUsernameEnv+"="+username,
		askpassPasswordEnv+"="+token,
	)
	return a, nil
}

// Environ returns the environment additions authenticating git
// invocations; extend exec.Cmd.Env with them.
func (a *Auth) Environ() []string { return a.env }

// Askpass answers git's credential prompt when git started this binary
// as its GIT_ASKPASS helper, reporting whether it did. Call it first in
// main, before flag parsing, and return when it reports true.
func Askpass() bool {
	password, ok := os.LookupEnv(askpassPasswordEnv)
	if !ok || len(os.Args) != 2 {
		return false
	}
	fmt.Println(askpassAnswer(os.Args[1], os.Getenv(askpassUsernameEnv), password))
	return true
}

func askpassAnswer(prompt, username, password string) string {
	switch {
	case strings.HasPrefix(prompt, "Username"):
		return username
	case strings.HasPrefix(prompt, "Password"):
		return password
	}
	return ""
}
