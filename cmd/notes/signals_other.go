//go:build !aix && !darwin && !dragonfly && !freebsd && !illumos && !linux && !netbsd && !openbsd && !solaris && !windows

package main

func configureSignals() {}

func isBrokenPipe(error) bool { return false }
