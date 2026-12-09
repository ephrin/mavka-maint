//go:build !darwin

package app

import "errors"

func readOPArgv(pid int) ([]string, error) {
	return nil, errors.New("process argument inspection requires macOS")
}
