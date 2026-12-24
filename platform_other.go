//go:build !windows && !linux

package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
)

func sendKeysPlatform(keys []string) error {
	return errors.New("A billentyűkombinációk ezen a rendszeren nem támogatottak")
}

func runShellPlatform(cmdKey string) error {
	return errors.New("A programindító gombok ezen a rendszeren nem támogatottak")
}

func openURLPlatform(rawURL string) error {
	return exec.Command("open", rawURL).Start()
}

func openAppWindow(rawURL string) error {
	return openURLPlatform(rawURL)
}

func runAppWindow(rawURL string) error {
	if err := openAppWindow(rawURL); err != nil {
		return err
	}
	waitForSignal()
	return nil
}

func showErrorPlatform(message string) {
	fmt.Fprintln(os.Stderr, message)
}

func userDataDir() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".config", "stream-deck-obs")
}

func startOBSPlatform(customPath string) error {
	return errors.New("OBS automatikus indítása ezen a rendszeren nem támogatott")
}
