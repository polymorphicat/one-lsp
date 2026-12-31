//go:build !linux && !darwin && !windows

package main

import "errors"

func serveSocket(string) error { return errors.New("--socket requires macOS or Linux") }

func service(string) error { return errors.New("the per-user service requires macOS, Linux or Windows") }
