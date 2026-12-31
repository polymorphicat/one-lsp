//go:build !linux && !darwin

package main

import "errors"

func serveSocket(string) error { return errors.New("shared workspaces require macOS or Linux") }

func service(string) error { return errors.New("the per-user service requires macOS or Linux") }
