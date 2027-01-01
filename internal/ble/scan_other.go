//go:build !linux

package ble

import (
	"errors"

	"github.com/matbar87/klikaros/internal/lang"
)

func scan(<-chan struct{}, func([]byte), func() bool) error {
	return errors.New(lang.T("działa tylko w Linuksie"))
}
