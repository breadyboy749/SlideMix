// Command slidemix controls per-app volume with physical sliders connected
// to an Arduino-compatible board over USB serial.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"time"

	"slidemix/assets"
	"slidemix/internal/config"
	"slidemix/internal/engine"
	"slidemix/internal/gui"
	"slidemix/internal/install"
	"slidemix/internal/logging"
	"slidemix/internal/restart"
	"slidemix/internal/serialio"
	"slidemix/internal/update"
	"slidemix/internal/version"
)

func main() {
	verbose := flag.Bool("verbose", false, "write debug-level logs")
	showVersion := flag.Bool("version", false, "print the version and exit")
	doInstall := flag.Bool("install", false, "Linux: install this file for the current user, with an app-menu entry, and exit")
	doUninstall := flag.Bool("uninstall", false, "Linux: remove what -install added (settings are kept) and exit")
	flag.Parse()

	if *showVersion {
		fmt.Println("slidemix", version.Version)
		return
	}
	if *doInstall || *doUninstall {
		if err := runInstall(*doUninstall); err != nil {
			fmt.Fprintln(os.Stderr, "slidemix:", err)
			os.Exit(1)
		}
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

	// The program file, recorded before an update can rename it. Updates
	// replace this file and restart from it.
	exe, err := os.Executable()
	if err == nil {
		exe, err = filepath.EvalSymlinks(exe)
	}
	if err != nil {
		log.Warn("cannot locate own program file; updates are off", "error", err)
		exe = ""
	} else {
		// Remove the previous version left by an update (Windows) and any
		// interrupted download. Right after an update the old process may
		// still be exiting, so keep trying for a while.
		go func() {
			if err := update.CleanupSoon(context.Background(), exe, 30, 2*time.Second); err != nil {
				log.Warn("could not remove files left by an update", "error", err)
			}
		}()
	}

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
		Executable: exe,
	})
	// Settings are saved and the port released (or abandoned, if the
	// driver hung) by now; start the new copy last.
	if relaunch {
		log.Info("restarting", "automatic", automatic)
		var err error
		if exe != "" {
			err = restart.RelaunchExe(exe, automatic)
		} else {
			err = restart.Relaunch(automatic)
		}
		if err != nil {
			log.Error("restart failed", "error", err)
			return err
		}
	}
	log.Info("stopped")
	return nil
}

// runInstall handles -install and -uninstall.
func runInstall(uninstall bool) error {
	if runtime.GOOS != "linux" {
		return fmt.Errorf("-install and -uninstall are for Linux; on %s just run the program", runtime.GOOS)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	paths, err := install.DefaultPaths(os.Getenv, home)
	if err != nil {
		return err
	}
	if uninstall {
		if err := install.Uninstall(paths); err != nil {
			return err
		}
		fmt.Println("Removed SlideMix from", paths.Bin, "and the app menu. Settings were kept.")
		return nil
	}

	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if exe, err = filepath.EvalSymlinks(exe); err != nil {
		return err
	}
	if err := install.Install(exe, paths, assets.Icon); err != nil {
		return err
	}
	fmt.Println("Installed to", paths.Bin, "with an app-menu entry.")
	if !install.OnPath(filepath.Dir(paths.Bin), os.Getenv("PATH")) {
		fmt.Printf("Note: %s is not on your PATH, so start SlideMix from the app menu\nor with the full path.\n", filepath.Dir(paths.Bin))
	}
	if in, ok := install.InSerialGroup(); ok && !in {
		name := "$USER"
		if u := os.Getenv("USER"); u != "" {
			name = u
		}
		fmt.Println()
		fmt.Print(install.GroupHint(name, install.IsOSTree()))
	}
	return nil
}
