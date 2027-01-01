//go:build !darwin && !linux && !windows

package toolpath

import (
	"context"
	"errors"
)

func userPath(context.Context) (string, error) { return "", errors.New("not known here") }
