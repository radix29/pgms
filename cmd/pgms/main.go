// Command pgms is a terminal UI for managing PostgreSQL.
//
// Copied from gossms a71a4d2 (cmd/gossms/main.go at baseline ffa8e8b6afc7):
// the mode rule, the SIGHUP/SIGTERM watchdog and the panic report are
// unchanged, and App.FlushSaves runs after the loop as there. Not yet ported:
// the command line (P16; any argument but the version flags is refused until
// then, an existing .sql file excepted: the TUI opens it).
package main

import (
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/term"

	"github.com/radix29/pgms/internal/config"
	"github.com/radix29/pgms/internal/tui"
	"github.com/radix29/pgms/internal/version"
)

func main() {
	// Decided before anything opens a file or a tcell screen: CI and package
	// tests run without a TTY, where App.Run cannot start, and the command line
	// must never open the TUI's log file (two processes would share it).
	m := selectMode(os.Args[1:], int(os.Stdin.Fd()), int(os.Stdout.Fd()))
	switch m {
	case modeVersion:
		printVersion(os.Stdout)
		return
	case modeCLI:
		fmt.Fprintln(os.Stderr, noCLIMessage)
		os.Exit(2)
	case modeNoTerminal:
		fmt.Fprintln(os.Stderr, noTerminalMessage)
		os.Exit(1)
	}

	if logFile, err := config.OpenLogFile(); err == nil {
		log.SetOutput(logFile)
		defer logFile.Close()
	}

	app := tui.NewApp()
	if m == modeOpenFile {
		app.OpenAtStartup(os.Args[1])
	}
	loopReturned := watchTermSignals(app)
	err := run(app)
	loopReturned()
	if !errors.Is(err, errPanicked) {
		// Background saves still out when the loop returned would die with the process.
		app.FlushSaves(3 * time.Second)
	}
	if err != nil {
		// An error before the screen starts ("init screen") must still reach the
		// shell. run already reported a panic.
		if !errors.Is(err, errPanicked) {
			fmt.Fprintf(os.Stderr, "pgms error: %v\n", err)
		}
		log.Fatalf("pgms error: %v", err)
	}
}

// mode is what main runs for a given command line.
type mode int

const (
	modeTUI        mode = iota // bare pgms on a terminal
	modeVersion                // --version, -version, -v: the version block
	modeCLI                    // any other argument: the command line (P16)
	modeNoTerminal             // bare pgms with stdin or stdout not a terminal
	modeOpenFile               // pgms <existing file>.sql on a terminal: the TUI, the file open
)

// noTerminalMessage is bare pgms's refusal when stdio is redirected.
const noTerminalMessage = "pgms: the interactive UI needs a terminal on stdin and stdout"

// noCLIMessage is the answer to any argument but the version flags until the
// command line (P16) exists. Exit status 2, a usage error, as the command
// line's own will be for an unknown command.
const noCLIMessage = "pgms: the command line is not available yet; " +
	"run pgms with no arguments for the interactive UI, or pgms --version"

// isTerminal is term.IsTerminal, a variable so TestSelectMode can decide
// without a tty.
var isTerminal = term.IsTerminal

// selectMode is the mode rule: no arguments means the TUI, any argument the
// command line, the version flags and one existing .sql file (opened in the
// TUI, as gossms opens one) being the exceptions. The TUI also
// needs both stdin and stdout on a terminal: with them piped inside a terminal
// session tcell would still open /dev/tty (CONIN$ on Windows) and the TUI
// would start and wait for keys no one sends.
func selectMode(args []string, stdin, stdout int) mode {
	ui := modeTUI
	switch {
	case len(args) == 1 && isSQLFile(args[0]):
		ui = modeOpenFile
	case len(args) > 0:
		switch args[0] {
		case "--version", "-version", "-v":
			return modeVersion
		}
		return modeCLI
	}
	if !isTerminal(stdin) || !isTerminal(stdout) {
		return modeNoTerminal
	}
	return ui
}

// isSQLFile reports whether arg names an existing regular file with a .sql
// extension, in any case (Windows hands a file association FILE.SQL as
// named).
func isSQLFile(arg string) bool {
	if !strings.EqualFold(filepath.Ext(arg), ".sql") {
		return false
	}
	fi, err := os.Stat(arg)
	return err == nil && fi.Mode().IsRegular()
}

// errPanicked marks run's error for a recovered panic, which run reports to
// stderr itself.
var errPanicked = errors.New("panic")

// watchTermSignals saves every unsaved query panel when the terminal closes,
// ssh drops (SIGHUP) or the process is killed (SIGTERM). Both constants exist
// on every GOOS; on Windows they are never delivered.
//
// App.SaveOnSignal quits once saved, so Run returns and main exits normally.
// If Run is wedged, the exit below ends the process anyway: the text is on disk
// by then, and a hung process on a closed terminal is worse than an unrestored
// one.
//
// main calls the returned func as soon as Run returns and then owns the exit: a
// watchdog os.Exit would cut off main's FlushSaves(3s) mid-write.
func watchTermSignals(app *tui.App) (loopReturned func()) {
	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, syscall.SIGHUP, syscall.SIGTERM)
	returned := make(chan struct{})
	go watchdog(sigs, returned, func(sig os.Signal) { app.SaveOnSignal(sig, 2*time.Second) },
		2*time.Second, func() { os.Exit(1) })
	return sync.OnceFunc(func() { close(returned) })
}

// watchdog is watchTermSignals' goroutine, with save and exit injected for
// tests. After a signal it saves, then exits unless returned closes within grace.
func watchdog(sigs <-chan os.Signal, returned <-chan struct{}, save func(os.Signal), grace time.Duration, exit func()) {
	var sig os.Signal
	select {
	case sig = <-sigs:
	case <-returned:
		return
	}
	save(sig)
	select {
	case <-returned:
	case <-time.After(grace):
		log.Printf("exiting on %v: the event loop did not return", sig)
		exit()
	}
}

// printVersion writes version.Fields: the name line, then aligned
// "Label: value" lines. Packaging tests (P15) will match the bytes, so
// TestPrintVersionFormat pins them.
func printVersion(w io.Writer) {
	fields := version.Fields()
	fmt.Fprintf(w, "%s %s\n", version.Name, fields[0].Value)
	for _, f := range fields[1:] {
		fmt.Fprintf(w, "%-10s%s\n", f.Label+":", f.Value)
	}
}

// run reports a UI-goroutine panic instead of letting it vanish: a trace
// written on the alternate screen scrolls away with it, so recover after
// App.Run's deferred screen.Fini and log it plus a short line on the restored
// screen. Query panels with unsaved text go to config.RecoveredDir via
// App.EmergencySave and the files are named. Background goroutines use
// App.safego/safegoRepair/fanOut (tuikit's loop.Runner).
func run(app *tui.App) (err error) {
	defer func() {
		if r := recover(); r != nil {
			stack := string(debug.Stack())
			log.Printf("panic: %v\n%s", r, stack)
			fmt.Fprintf(os.Stderr, "pgms panicked: %v\n", r)
			if path, perr := config.LogFilePath(); perr == nil {
				fmt.Fprintf(os.Stderr, "A stack trace was written to %s\n", config.OnDiskPath(path))
			}
			saved, failed := app.EmergencySave()
			for _, path := range saved {
				log.Printf("unsaved query recovered to %s", config.OnDiskPath(path))
				fmt.Fprintf(os.Stderr, "Unsaved query recovered to %s\n", config.OnDiskPath(path))
			}
			for _, ferr := range failed {
				log.Printf("unsaved query not recovered: %v", ferr)
				fmt.Fprintf(os.Stderr, "Unsaved query NOT recovered: %v\n", ferr)
			}
			err = fmt.Errorf("%w: %v", errPanicked, r)
		}
	}()
	return app.Run()
}
