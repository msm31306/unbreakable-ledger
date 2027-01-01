//go:build !linux && !darwin

package disk

import (
	"errors"
	"os"
)

func lockFile(*os.File) error { return errors.New("only Linux and macOS are supported") }
