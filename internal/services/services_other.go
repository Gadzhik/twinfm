//go:build !windows

package services

import (
	"context"
	"errors"
)

const native = false

var errNative = errors.New("not on this system")

func findNative(bool) (Manager, bool)                { return Manager{}, false }
func listNative(context.Context) ([]Service, error)  { return nil, errNative }
func doNative(context.Context, string, string) error { return errNative }
func statusNative(context.Context, string) string    { return "" }
func eventArgs(string, int, bool) []string           { return nil }
