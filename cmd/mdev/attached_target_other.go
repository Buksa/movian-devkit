//go:build !unix

package main

import "errors"

func resolveNamedTarget(string) (attachedTarget, error) {
	return attachedTarget{}, errors.New("named sessions require Unix")
}
