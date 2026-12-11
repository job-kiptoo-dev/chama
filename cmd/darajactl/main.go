// Command darajactl registers the C2B callback URLs with Daraja and, in the
// sandbox only, simulates C2B payments. It reads configuration from the
// process environment and never modifies it.
//
// Usage:
//
//	darajactl register-url [-api-version v2|v1] [-dry-run]
//	darajactl simulate -amount N -ref X [-msisdn 2547XXXXXXXX]
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"regexp"

	"chama/pkg/config"
	"chama/pkg/daraja"
)

const usage = `usage:
  darajactl register-url [-api-version v2|v1] [-dry-run]
  darajactl simulate -amount N -ref X [-msisdn 2547XXXXXXXX]   (sandbox only)
`

// errUsage marks a command-line mistake (exit status 2).
var errUsage = errors.New("usage error")

// ErrNotSandbox is returned when simulate is run outside the sandbox.
var ErrNotSandbox = errors.New("simulate refuses to run unless DARAJA_ENV=sandbox")

var msisdnRe = regexp.MustCompile(`^254[0-9]{9}$`)

// env holds everything run needs from the outside world.
type env struct {
	lookup     config.Lookup
	stdout     io.Writer
	stderr     io.Writer
	httpClient *http.Client // nil uses the daraja default (15s timeout)
	baseURL    func(darajaEnv string) (string, error)
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	err := run(ctx, os.Args[1:], env{
		lookup:  os.Getenv,
		stdout:  os.Stdout,
		stderr:  os.Stderr,
		baseURL: daraja.BaseURLFor,
	})
	if err == nil {
		return
	}
	fmt.Fprintln(os.Stderr, "darajactl:", err)
	if errors.Is(err, errUsage) {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	os.Exit(1)
}

func run(ctx context.Context, args []string, e env) error {
	if len(args) == 0 {
		return fmt.Errorf("%w: missing subcommand", errUsage)
	}
	switch args[0] {
	case "register-url":
		return registerURL(ctx, args[1:], e)
	case "simulate":
		return simulate(ctx, args[1:], e)
	case "-h", "-help", "--help", "help":
		_, err := fmt.Fprint(e.stdout, usage)
		return err
	default:
		return fmt.Errorf("%w: unknown subcommand %q", errUsage, args[0])
	}
}

func newFlagSet(name string, e env) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(e.stderr)
	return fs
}

func parseFlags(fs *flag.FlagSet, args []string) error {
	if err := fs.Parse(args); err != nil {
		return fmt.Errorf("%w: %v", errUsage, err)
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("%w: unexpected arguments %v", errUsage, fs.Args())
	}
	return nil
}

func registerURL(ctx context.Context, args []string, e env) error {
	fs := newFlagSet("register-url", e)
	version := fs.String("api-version", daraja.APIVersionV2, "RegisterURL API version: v2 or v1")
	dryRun := fs.Bool("dry-run", false, "print the request (token redacted) without calling Daraja")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	path, err := daraja.RegisterURLPath(*version)
	if err != nil {
		return fmt.Errorf("%w: %v", errUsage, err)
	}

	cfg, err := config.LoadCLI(e.lookup)
	if err != nil {
		return err
	}
	confirmURL, validateURL, err := daraja.CallbackURLs(cfg.PublicBaseURL, cfg.CallbackPathToken)
	if err != nil {
		return err
	}
	base, err := e.baseURL(cfg.DarajaEnv)
	if err != nil {
		return err
	}
	req := daraja.NewRegisterURLRequest(cfg.Shortcode, confirmURL, validateURL)

	if *dryRun {
		body, err := json.MarshalIndent(req, "", "  ")
		if err != nil {
			return fmt.Errorf("encode request: %w", err)
		}
		_, err = fmt.Fprintf(e.stdout, "dry run (DARAJA_ENV=%s): POST %s%s\n%s\n",
			cfg.DarajaEnv, base, path, daraja.RedactToken(string(body), cfg.CallbackPathToken))
		return err
	}

	client := daraja.NewClient(base, cfg.ConsumerKey, cfg.ConsumerSecret, e.httpClient)
	token, err := client.Token(ctx)
	if err != nil {
		return err
	}
	resp, err := client.RegisterURL(ctx, token, *version, req)
	if err != nil {
		if *version == daraja.APIVersionV2 {
			return fmt.Errorf("%w (if v2 is not enabled for this shortcode, retry with -api-version v1)", err)
		}
		return err
	}
	return printResponse(e.stdout, "register-url "+*version+" (DARAJA_ENV="+cfg.DarajaEnv+")", resp)
}

func simulate(ctx context.Context, args []string, e env) error {
	fs := newFlagSet("simulate", e)
	amount := fs.Int64("amount", 0, "amount in whole KES (required, > 0)")
	ref := fs.String("ref", "", "BillRefNumber (required)")
	msisdn := fs.String("msisdn", daraja.SandboxMSISDN, "payer phone number, 2547XXXXXXXX")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	if *amount <= 0 {
		return fmt.Errorf("%w: -amount must be greater than 0", errUsage)
	}
	if *ref == "" {
		return fmt.Errorf("%w: -ref is required", errUsage)
	}
	if !msisdnRe.MatchString(*msisdn) {
		return fmt.Errorf("%w: -msisdn must look like 2547XXXXXXXX", errUsage)
	}

	cfg, err := config.LoadCLI(e.lookup)
	if err != nil {
		return err
	}
	if cfg.DarajaEnv != config.EnvSandbox {
		return ErrNotSandbox
	}
	base, err := e.baseURL(cfg.DarajaEnv)
	if err != nil {
		return err
	}

	client := daraja.NewClient(base, cfg.ConsumerKey, cfg.ConsumerSecret, e.httpClient)
	token, err := client.Token(ctx)
	if err != nil {
		return err
	}
	resp, err := client.Simulate(ctx, token, daraja.NewSimulateRequest(cfg.Shortcode, *amount, *msisdn, *ref))
	if err != nil {
		return err
	}
	return printResponse(e.stdout, "simulate (DARAJA_ENV=sandbox)", resp)
}

func printResponse(w io.Writer, label string, resp daraja.Response) error {
	b, err := json.MarshalIndent(resp, "", "  ")
	if err != nil {
		return fmt.Errorf("encode response: %w", err)
	}
	_, err = fmt.Fprintf(w, "%s ok:\n%s\n", label, b)
	return err
}
