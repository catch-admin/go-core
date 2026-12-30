//go:build !unix

package installer

import "errors"

// A detached process would outlive go run or a Windows service manager.
func canStartDev() bool  { return false }
func restart(bool) error { return errors.New("restart the application to load .env") }
