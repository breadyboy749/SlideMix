// Command slidemix controls per-app volume with physical sliders connected
// to an Arduino-compatible board over USB serial.
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime/debug"
	"time"

	"slidemix/internal/config"
	"slidemix/internal/engine"
	"slidemix/internal/gui"
	"slidemix/internal/logging"
	"slidemix/internal/restart"
	"slidemix/internal/serialio"
	"slidemix/internal/version"
)

func main() {
	verbose := flag.Bool("verbose", false, "write debug-level logs")
	showVersion := flag.Bool("version", false, "print the version and exit")
	flag.Parse()

	if *showVersion {
		fmt.Println("slidemix", version.Version)
		return
	}
	if err := run(*verbose); err != nil {
		fmt.Fprintln(os.Stderr, "slidemix:", err)
		os.Exit(1)
	}
}

func run(verbose bool) error {
	dir, err := config.Dir()
	if err != nil {
		return err
	}
	log, logFile, err := logging.Open(dir, verbose)
	if err != nil {
		return err
	}
	defer logFile.Close()
	defer func() {
		if r := recover(); r != nil {
			log.Error("crash", "panic", r, "stack", string(debug.Stack()))
			panic(r)
		}
	}()

	log.Info("starting", "version", version.Version)

	path := filepath.Join(dir, "config.json")
	cfg, loadErr := config.Load(path)
	if loadErr != nil {
		// Keep the unreadable file so the user's settings aren't silently lost.
		backup := fmt.Sprintf("%s.bad-%s", path, time.Now().Format("20060102-150405"))
		if err := os.Rename(path, backup); err != nil {
			log.Error("could not back up unreadable config", "error", err)
		}
		log.Warn("config unreadable, using defaults", "error", loadErr, "backup", backup)
	}

	eng := engine.New(log, cfg, nil, serialio.Runner{})
	relaunch, automatic := gui.Run(gui.Options{
		Log:        log,
		Engine:     eng,
		ConfigPath: path,
		ConfigDir:  dir,
		LoadError:  loadErr,
	})
	// Settings are saved and the port released (or abandoned, if the
	// driver hung) by now; start the new copy last.
	if relaunch {
		log.Info("restarting", "automatic", automatic)
		if err := restart.Relaunch(automatic); err != nil {
			log.Error("restart failed", "error", err)
			return err
		}
	}
	log.Info("stopped")
	return nil
}
