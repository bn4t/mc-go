//go:build !unix

package main

import "os"

func lockWorldDir(string) (*os.File, error) { return nil, nil }
