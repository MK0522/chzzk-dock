package core

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// The portable packaging script sets this with -ldflags -X. Filenames,
// environment variables and neighbouring files never change the edition.
var distribution = "installed"
var portableDataDir string

func IsPortable() bool { return distribution == "portable" }

// InitPortableData is called before settings, logging or child windows start.
func InitPortableData() error {
	if !IsPortable() {
		return nil
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	dir, err := preparePortableData(exe)
	if err == nil {
		portableDataDir = dir
	}
	return err
}

func preparePortableData(exe string) (string, error) {
	parent, err := filepath.EvalSymlinks(filepath.Dir(exe))
	if err != nil {
		return "", err
	}
	dir := filepath.Join(parent, "Data")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	actual, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", err
	}
	if !strings.EqualFold(dir, actual) {
		return "", fmt.Errorf("portable Data must be a directory next to the executable")
	}
	f, err := os.CreateTemp(dir, ".write-check-*")
	if err != nil {
		return "", err
	}
	closeErr := f.Close()
	removeErr := os.Remove(f.Name())
	if closeErr != nil {
		return "", closeErr
	}
	return dir, removeErr
}

// SetPortableForTest switches edition to portable with dir for tests and returns a restore func.
func SetPortableForTest(dir string) func() {
	oldEdition, oldDir := distribution, portableDataDir
	distribution, portableDataDir = "portable", dir
	return func() { distribution, portableDataDir = oldEdition, oldDir }
}
