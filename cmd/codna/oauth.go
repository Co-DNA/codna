package main

import (
	"context"
	"flag"
	"fmt"
	"strings"

	"github.com/Co-DNA/codna/internal/connection"
)

// oauthCmd registers the instance's OAuth apps (docs/adr/0032): what people
// sign their connections in through, each internal to the company's own
// Google Cloud project or Microsoft tenant, or any OAuth 2.0 provider. An
// app's secret comes from a prompt, or a line on standard input, never a
// flag.
func oauthCmd(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return errUsage
	}
	m := &management{}
	defer m.close()

	sub, args := args[0], args[1:]
	flags := flag.NewFlagSet("oauth "+sub, flag.ContinueOnError)
	asJSON := flags.Bool("json", false, "print JSON")
	switch sub {
	case "list":
		if err := m.ready(ctx, parseAll(flags, args) == nil); err != nil {
			return err
		}
		svc, err := m.connections()
		if err != nil {
			return err
		}
		apps, err := svc.Apps(ctx, m.actor)
		if err != nil {
			return err
		}
		if *asJSON {
			return printJSON(map[string]any{"apps": apps, "redirect_url": svc.RedirectURL()})
		}
		fmt.Printf("Register this redirect address with each provider: %s\n\n", svc.RedirectURL())
		tw := table()
		fmt.Fprintln(tw, "NAME\tPROVIDER\tCLIENT ID\tTENANT\tCONNECTIONS\tSCOPES\t")
		for _, a := range apps {
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%d\t%s\t\n", a.Name, a.Provider, a.ClientID, dash(a.Tenant), a.Uses, strings.Join(a.Scopes, " "))
		}
		return tw.Flush()

	case "add":
		provider := flags.String("provider", "", "google, microsoft, or oauth2 for any other OAuth 2.0 provider")
		clientID := flags.String("client-id", "", "the client id its provider gave it")
		tenant := flags.String("tenant", "", "microsoft: the tenant's id or domain")
		authorize := flags.String("authorize-url", "", "oauth2: its authorize address")
		token := flags.String("token-url", "", "oauth2: its token address")
		revoke := flags.String("revoke-url", "", "oauth2: its revoke address, where it has one")
		scopes := flags.String("scopes", "", "the scopes people may ask for, comma-separated")
		if err := m.ready(ctx, parseAll(flags, args) == nil && flags.NArg() == 1); err != nil {
			return err
		}
		svc, err := m.connections()
		if err != nil {
			return err
		}
		secret, err := newSecretReader().read("its client secret")
		if err != nil {
			return err
		}
		app, err := svc.CreateApp(ctx, m.actor, connection.AppInput{
			Name: flags.Arg(0), Provider: *provider, ClientID: *clientID, Secret: secret, Tenant: *tenant,
			AuthorizeURL: *authorize, TokenURL: *token, RevokeURL: *revoke, Scopes: splitComma(*scopes),
		})
		if err != nil {
			return err
		}
		fmt.Printf("Registered %s (%s). Its redirect address, to register with the provider: %s\n", app.Name, app.Provider, svc.RedirectURL())
		return nil

	case "change":
		clientID := flags.String("client-id", "", "a new client id")
		secret := flags.Bool("secret", false, "a new client secret, which is asked for")
		tenant := flags.String("tenant", "", "microsoft: a new tenant")
		scopes := flags.String("scopes", "", "the scopes people may ask for, comma-separated, replacing them")
		if err := m.ready(ctx, parseAll(flags, args) == nil && flags.NArg() == 1); err != nil {
			return err
		}
		svc, err := m.connections()
		if err != nil {
			return err
		}
		var ch connection.AppChange
		flags.Visit(func(f *flag.Flag) {
			switch f.Name {
			case "client-id":
				ch.ClientID = clientID
			case "tenant":
				ch.Tenant = tenant
			case "scopes":
				list := splitComma(*scopes)
				ch.Scopes = &list
			}
		})
		if *secret {
			value, err := newSecretReader().read("its new client secret")
			if err != nil {
				return err
			}
			ch.Secret = &value
		}
		app, err := svc.UpdateApp(ctx, m.actor, flags.Arg(0), ch)
		if err != nil {
			return err
		}
		fmt.Printf("Changed %s.\n", app.Name)
		return nil

	case "remove":
		if err := m.ready(ctx, parseAll(flags, args) == nil && flags.NArg() == 1); err != nil {
			return err
		}
		svc, err := m.connections()
		if err != nil {
			return err
		}
		if err := svc.DeleteApp(ctx, m.actor, flags.Arg(0)); err != nil {
			return err
		}
		fmt.Printf("Removed %s. Connections that signed in through it need signing in again, through another.\n", flags.Arg(0))
		return nil
	}
	return errUsage
}
