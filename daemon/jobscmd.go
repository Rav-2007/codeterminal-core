package main

import (
	"errors"
	"log"
	"os"

	"mochiii/clients/tui"
)

// runJobsCommand is `mochiii jobs`: the scheduled jobs, which are the terminal
// client's (clients/tui/jobscli.go, docs/SCHEDULER.md). It is a row of the
// subcommand table so the one binary dispatches it and --help names it, and
// it runs as the client role does: set up by setUpClient, and exiting with
// the client's code. A timer starts `mochiii jobs run <name> --timer`, which
// only `mochiii jobs add`, typed by a person at a terminal, ever installs.
func runJobsCommand(args []string, _ *log.Logger) error {
	if programName(os.Args[0]) == daemonProgramName {
		return errors.New("jobs belong to the terminal app: run `mochiii jobs`")
	}
	setUpClient()
	os.Exit(tui.JobsMain(args))
	return nil
}
