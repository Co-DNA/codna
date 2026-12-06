package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"

	"golang.org/x/term"

	"github.com/Co-DNA/codna/internal/auth"
	"github.com/Co-DNA/codna/internal/config"
	"github.com/Co-DNA/codna/internal/domain"
)

// bootstrap creates the first person.
//
// Separate from `serve` on purpose: a server that provisions an account on
// boot from environment variables leaves those credentials in the process
// environment, the container spec, and usually a git history.
//
// The first person is a person like any other: they read what they own and
// what is shared with them, and they run nothing. Running the instance is
// management's (docs/adr/0013). With --service-token, bootstrap also issues a
// management token, printed once, for whatever does that: a script, a
// configuration tool, a hosting console. Hosting passes --sso-only as well, so
// it never holds a password for the person it created.
func bootstrap(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("bootstrap", flag.ContinueOnError)
	withToken := flags.Bool("service-token", false,
		"also issue a management token, printed once, for running the instance")
	tokenName := flags.String("token-name", "bootstrap", "name for the management token")
	tokenScope := flags.String("token-scope", auth.TokenScopeManage,
		`scope of that token: "manage", or "watch" to only read status and usage`)
	ssoOnly := flags.Bool("sso-only", false,
		"create the person without a password; they sign in through the identity provider")
	if err := parseAll(flags, args); err != nil {
		return errUsage
	}
	if *tokenScope != auth.TokenScopeManage {
		return fmt.Errorf("--token-scope %q: tokens have one scope now, %q. Admin and read tokens "+
			"acted as an admin who could read everything, and there are no admins (docs/adr/0013)",
			*tokenScope, auth.TokenScopeManage)
	}

	m, err := openManagement(ctx)
	if err != nil {
		return err
	}
	defer m.close()

	email := m.cfg.BootstrapEmail
	name := m.cfg.BootstrapName
	if flags.NArg() > 0 {
		email = flags.Arg(0)
	}
	if email == "" {
		return errors.New("no email given: pass one as an argument or set CODNA_BOOTSTRAP_EMAIL")
	}

	counts, err := m.st.CountUsers(ctx)
	if err != nil {
		return fmt.Errorf("count people: %w", err)
	}
	if counts.Active+counts.Inactive > 0 {
		return errors.New("this instance already has people; add more with `codna people create`")
	}

	// A person who signs in through the identity provider has no password to
	// prompt for. This is the hosted flow: whoever provisions the instance
	// creates its first person without ever holding a credential for them.
	password := ""
	if !*ssoOnly {
		if password, err = readPassword("CODNA_BOOTSTRAP_PASSWORD"); err != nil {
			return err
		}
	}

	person, err := m.auth.CreatePerson(ctx, m.actor, email, name, password)
	if err != nil {
		return err
	}

	if !*withToken {
		fmt.Printf("Created %s (%s), the first person here.\n", person.Email, person.ID)
		fmt.Println("Run the instance with `codna people`, `codna groups` and `codna tokens`, " +
			"or issue a management token for the API with `codna tokens create`.")
		return nil
	}

	token, secret, err := m.auth.IssueToken(ctx, m.actor, *tokenName, auth.TokenScopeManage, 0)
	if err != nil {
		return fmt.Errorf("issue management token: %w", err)
	}
	// With --service-token, stdout is the token and nothing else, so
	// `TOKEN=$(codna bootstrap --service-token …)` captures exactly it. Every
	// line meant for a person goes to stderr. The first version printed the
	// "Created" line to stdout too, and the first script to capture the output
	// sent a two-line header and got 400s back.
	fmt.Fprintf(os.Stderr, "Created %s (%s), the first person here.\n", person.Email, person.ID)
	fmt.Fprintf(os.Stderr,
		"Management token %q. Shown once; store it now. It runs the instance and never reads it.\n"+
			"Use it as: Authorization: Bearer <token>   (REST API only; not accepted by /mcp)\n",
		token.Name)
	fmt.Println(secret)
	return nil
}

// readPassword prefers an interactive prompt with echo disabled. A password
// passed as an argument would land in shell history and in `ps` output, so it
// is not offered; the setting named, or a former name of it, exists for
// unattended provisioning and is documented as the weaker option.
func readPassword(setting string) (string, error) {
	if fromEnv := config.Value(setting, os.Getenv); fromEnv != "" {
		return fromEnv, nil
	}

	if !term.IsTerminal(int(os.Stdin.Fd())) {
		return "", fmt.Errorf("no terminal for a password prompt; set %s for unattended setup", setting)
	}

	fmt.Fprint(os.Stderr, "Password (at least 12 characters): ")
	first, err := term.ReadPassword(int(os.Stdin.Fd()))
	fmt.Fprintln(os.Stderr)
	if err != nil {
		return "", fmt.Errorf("read password: %w", err)
	}

	fmt.Fprint(os.Stderr, "Repeat: ")
	second, err := term.ReadPassword(int(os.Stdin.Fd()))
	fmt.Fprintln(os.Stderr)
	if err != nil {
		return "", fmt.Errorf("read password: %w", err)
	}

	if string(first) != string(second) {
		return "", errors.New("passwords do not match")
	}
	return string(first), nil
}

// The management principal acting through the command line.
var cliManagement = domain.Management(domain.AuthCLI, [16]byte{})
