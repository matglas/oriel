package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/matglas/oriel/internal/launchd"
)

const serviceUsage = `oriel service — macOS launchd LaunchAgent

  oriel service install [flags]
      Write ~/Library/LaunchAgents/oriel.plist and load it with launchctl.
      Run this yourself in a terminal outside nono; the service itself runs
      outside nono and starts at login.
      --dry-run, --print   Print the plist and launchctl commands; write nothing.
      --force              Overwrite an existing plist.
      --host HOST          HOST for the service; a comma-separated list is allowed
                           (default: current value/127.0.0.1).
      --port PORT          PORT for the service (default: current value/4139).
      --roots DIRS         comma-separated project roots (default: current value/~/Projects).
      --state-dir DIR      registry directory (default: current value/~/.local/share/oriel).
      --bd PATH            bd binary for the service (default: from PATH).

  oriel service uninstall [--dry-run]
      Stop the LaunchAgent and remove its plist. State and logs are kept.

  oriel service restart [--dry-run] [--force]
      Replace the running LaunchAgent process with a fresh serve and wait up to
      5s for the new pid. Run it from a terminal outside the job.

  oriel service status
      Report whether the plist exists and whether launchd has the job loaded.
`

func cmdService(args []string) error {
	if len(args) == 0 {
		fmt.Fprint(os.Stderr, serviceUsage)
		return errors.New("usage: oriel service install|uninstall|restart|status")
	}
	switch args[0] {
	case "install":
		return serviceInstall(args[1:])
	case "uninstall":
		return serviceUninstall(args[1:])
	case "restart":
		return serviceRestart(args[1:])
	case "status":
		return serviceStatus(args[1:])
	case "help", "--help", "-h":
		fmt.Fprint(os.Stdout, serviceUsage)
		return nil
	default:
		fmt.Fprintf(os.Stderr, "oriel: unknown service command %q\n\n%s", args[0], serviceUsage)
		return errors.New("unknown service command")
	}
}

func serviceInstall(args []string) error {
	fs := flag.NewFlagSet("oriel service install", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	fs.Usage = func() { fmt.Fprint(fs.Output(), serviceUsage) }
	var opts launchd.Options
	var dryRun, printOnly bool
	fs.StringVar(&opts.Host, "host", "", "HOST for the service (comma-separated list allowed)")
	fs.StringVar(&opts.Port, "port", "", "PORT for the service")
	fs.StringVar(&opts.Roots, "roots", "", "comma-separated project roots for the service")
	fs.StringVar(&opts.StateDir, "state-dir", "", "registry directory for the service")
	fs.StringVar(&opts.BDPath, "bd", "", "bd binary for the service")
	fs.BoolVar(&opts.Force, "force", false, "overwrite an existing plist")
	fs.BoolVar(&dryRun, "dry-run", false, "print the plist and commands without changing anything")
	fs.BoolVar(&printOnly, "print", false, "same as --dry-run")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected service install argument %q", fs.Arg(0))
	}
	opts.DryRun = dryRun || printOnly
	paths, err := launchd.PathsFor(opts)
	if err != nil {
		return err
	}
	plist, err := launchd.Plist(opts)
	if err != nil {
		return err
	}
	if opts.DryRun {
		fmt.Printf("plist: %s\nlog:   %s\n       %s\n\n", paths.Plist, paths.StdoutLog, paths.StderrLog)
		fmt.Print(string(plist))
		fmt.Println("\ncommands:")
		for _, cmd := range []string{
			"/bin/launchctl bootout gui/$(id -u)/oriel",
			"/bin/launchctl bootstrap gui/$(id -u) " + paths.Plist,
			"/bin/launchctl enable gui/$(id -u)/oriel",
			"/bin/launchctl kickstart -k gui/$(id -u)/oriel",
		} {
			fmt.Println(" ", cmd)
		}
		return nil
	}
	path, commands, err := launchd.Install(opts)
	if err != nil {
		return err
	}
	fmt.Printf("installed %s\nlog:   %s\n       %s\n", path, paths.StdoutLog, paths.StderrLog)
	for _, cmd := range commands {
		fmt.Println("  ", cmd)
	}
	fmt.Println("the service starts at login; check it with: oriel service status")
	return nil
}

func serviceUninstall(args []string) error {
	fs := flag.NewFlagSet("oriel service uninstall", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	var opts launchd.Options
	fs.BoolVar(&opts.DryRun, "dry-run", false, "print commands without changing anything")
	if err := fs.Parse(args); err != nil {
		return err
	}
	commands, err := launchd.Uninstall(opts)
	if err != nil {
		return err
	}
	for _, cmd := range commands {
		fmt.Println("  ", cmd)
	}
	if opts.DryRun {
		return nil
	}
	fmt.Println("uninstalled; logs and registry were kept")
	return nil
}

func serviceRestart(args []string) error {
	fs := flag.NewFlagSet("oriel service restart", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	var opts launchd.Options
	fs.BoolVar(&opts.DryRun, "dry-run", false, "print commands without changing anything")
	fs.BoolVar(&opts.Force, "force", false, "allow restart from inside the job (dangerous)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	result, commands, err := launchd.Restart(opts)
	if err != nil {
		return err
	}
	for _, cmd := range commands {
		fmt.Println("  ", cmd)
	}
	if opts.DryRun {
		return nil
	}
	fmt.Printf("restarted oriel (pid %d)\n", result.Pid)
	if result.Program != "" && result.Program != result.Executable {
		fmt.Printf("note: launchd runs %s, not %s; reinstall with --force to change it\n", result.Program, result.Executable)
	}
	return nil
}

func serviceStatus(args []string) error {
	fs := flag.NewFlagSet("oriel service status", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	var opts launchd.Options
	if err := fs.Parse(args); err != nil {
		return err
	}
	report, err := launchd.Status(opts)
	if err != nil {
		return err
	}
	plistState := "missing"
	if report.PlistExists {
		plistState = "present"
	} else if !report.PlistVisible {
		plistState = "not visible in this sandbox"
	}
	fmt.Printf("plist:  %s (%s)\n", report.PlistPath, plistState)
	if report.Loaded {
		fmt.Printf("job:    loaded gui/%d/oriel", os.Getuid())
		if report.Pid > 0 {
			fmt.Printf(" · pid %d", report.Pid)
		}
		fmt.Println()
		if report.Program != "" {
			fmt.Printf("binary: %s\n", report.Program)
		}
	} else {
		fmt.Println("job:    not loaded")
		if report.Detail != "" {
			fmt.Println(strings.TrimSpace(report.Detail))
		}
	}
	return nil
}
