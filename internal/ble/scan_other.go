//go:build !linux

package ble

import "errors"

func scan(<-chan struct{}, func([]byte)) error { return errors.New("działa tylko w Linuksie") }
