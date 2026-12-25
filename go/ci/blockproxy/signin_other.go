//go:build !windows

package main

import "errors"

type signIn struct{}

func (*signIn) accept(string, []byte) ([]byte, string, error) {
	return nil, "", errors.New("Windows only")
}
